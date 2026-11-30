package supervisor

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func goodEntry(domain string) Entry {
	return Entry{Domain: domain, APISecret: "testkey0123456789abcdef0123456789ab", ServerURL: "https://connect.home.arpa:5050", ProxyPass: []string{"127.0.0.1:8082"}}
}

func testDaemon(t *testing.T, registry string, command func(string) *exec.Cmd) *Daemon {
	t.Helper()
	state := t.TempDir()
	return NewDaemon(Options{
		Registry: registry,
		State:    state,
		Interval: 10 * time.Millisecond,
		Command:  command,
		Log:      func(string, ...any) {},
	})
}

func sleeper(string) *exec.Cmd { return exec.Command("sleep", "30") }

func TestValidateRefusesBadEntries(t *testing.T) {
	bad := map[string]Entry{
		"empty domain":    {Domain: "", APISecret: "k", ServerURL: "https://a:5050", ProxyPass: []string{"127.0.0.1:1"}},
		"bad domain":      {Domain: "Bad Name", APISecret: "k", ServerURL: "https://a:5050", ProxyPass: []string{"127.0.0.1:1"}},
		"no key":          {Domain: "app.test", ServerURL: "https://a:5050", ProxyPass: []string{"127.0.0.1:1"}},
		"http server":     {Domain: "app.test", APISecret: "k", ServerURL: "http://a:5050", ProxyPass: []string{"127.0.0.1:1"}},
		"no service":      {Domain: "app.test", APISecret: "k", ServerURL: "https://a:5050"},
		"service no port": {Domain: "app.test", APISecret: "k", ServerURL: "https://a:5050", ProxyPass: []string{"127.0.0.1"}},
		"relative CA":     {Domain: "app.test", APISecret: "k", ServerURL: "https://a:5050", ProxyPass: []string{"127.0.0.1:1"}, CAFile: "ca.pem"},
	}
	for name, e := range bad {
		if err := e.Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := goodEntry("app.home.arpa").Validate(); err != nil {
		t.Fatalf("good entry refused: %v", err)
	}
	if err := goodEntry("localhost").Validate(); err != nil {
		t.Fatalf("localhost refused: %v", err)
	}
}

func TestRegistrySavesAndLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "domains.json")
	if entries, err := Load(path); err != nil || len(entries) != 0 {
		t.Fatalf("missing registry: %v, %v", entries, err)
	}
	if err := Save(path, []Entry{goodEntry("b.test"), goodEntry("a.test")}); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("registry mode %v, want 0640 (it holds keys)", info.Mode().Perm())
	}
	entries, err := Load(path)
	if err != nil || len(entries) != 2 || entries[0].Domain != "a.test" {
		t.Fatalf("round trip: %+v, %v", entries, err)
	}
}

// The daemon starts a process for each registered domain, and stops it when it is removed.
func TestDaemonStartsAndStopsDomains(t *testing.T) {
	registry := filepath.Join(t.TempDir(), "domains.json")
	Save(registry, []Entry{goodEntry("app.test")})
	d := testDaemon(t, registry, sleeper)
	now := time.Now()
	d.reconcile(now)
	c := d.children["app.test"]
	if c == nil || c.cmd == nil || c.pid == 0 {
		t.Fatal("no process for a registered domain")
	}
	pid := c.pid

	Save(registry, nil)
	d.reconcile(now.Add(time.Second))
	if _, ok := d.children["app.test"]; ok {
		t.Fatal("removed domain still supervised")
	}
	if _, err := os.Stat(d.configPath("app.test")); !os.IsNotExist(err) {
		t.Fatal("configuration of a removed domain was kept")
	}
	_ = pid
}

// A process that dies is restarted after its backoff.
func TestDaemonRestartsADeadProcess(t *testing.T) {
	registry := filepath.Join(t.TempDir(), "domains.json")
	Save(registry, []Entry{goodEntry("app.test")})
	d := testDaemon(t, registry, func(string) *exec.Cmd { return exec.Command("sh", "-c", "exit 3") })
	t0 := time.Now()
	d.reconcile(t0)
	c := d.children["app.test"]
	<-c.done

	d.reconcile(t0.Add(time.Second))
	if c.restarts != 1 || c.cmd != nil {
		t.Fatalf("after death: restarts=%d running=%v", c.restarts, c.cmd != nil)
	}
	d.reconcile(t0.Add(5 * time.Second))
	if c.cmd == nil {
		t.Fatal("not restarted after its backoff")
	}
	<-c.done
}

// A changed key or service restarts the process with the new configuration.
func TestDaemonRestartsOnConfigChange(t *testing.T) {
	registry := filepath.Join(t.TempDir(), "domains.json")
	Save(registry, []Entry{goodEntry("app.test")})
	d := testDaemon(t, registry, sleeper)
	now := time.Now()
	d.reconcile(now)
	first := d.children["app.test"].pid

	changed := goodEntry("app.test")
	changed.ProxyPass = []string{"127.0.0.1:9999"}
	Save(registry, []Entry{changed})
	d.reconcile(now.Add(time.Second))
	c := d.children["app.test"]
	if c.pid == first || c.cmd == nil {
		t.Fatalf("configuration change did not restart the process (pid %d -> %d)", first, c.pid)
	}
	t.Cleanup(func() { d.stop(c) })
}

// The configuration of a domain is the one the single-domain client reads.
func TestRenderedConfigHasTheClientKeys(t *testing.T) {
	data, err := renderConfig(goodEntry("app.test"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := yaml.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"domain", "api_secret", "server_url", "proxy_pass"} {
		if _, ok := got[k]; !ok {
			t.Errorf("rendered configuration misses %q: %s", k, data)
		}
	}
}

// list reports the state the daemon wrote, and no key.
func TestStatusHoldsNoKey(t *testing.T) {
	registry := filepath.Join(t.TempDir(), "domains.json")
	Save(registry, []Entry{goodEntry("app.test")})
	d := testDaemon(t, registry, sleeper)
	d.reconcile(time.Now())
	t.Cleanup(func() { d.stop(d.children["app.test"]) })
	data, _ := os.ReadFile(filepath.Join(d.opts.State, "status.json"))
	if strings.Contains(string(data), goodEntry("x").APISecret) {
		t.Fatal("status file holds a key")
	}
	var list []Status
	if err := json.Unmarshal(data, &list); err != nil || len(list) != 1 || list[0].State != "running" {
		t.Fatalf("status: %s (%v)", data, err)
	}
}
