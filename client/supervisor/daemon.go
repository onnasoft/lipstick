package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

// Options configures the daemon. Command, when nil, runs Self with the domain's configuration.
type Options struct {
	Registry string
	State    string
	Self     string
	Interval time.Duration
	Command  func(configPath string) *exec.Cmd
	Log      func(format string, args ...any)
}

// Status is what `list` shows for each registered domain. It holds no key.
type Status struct {
	Domain   string    `json:"domain"`
	State    string    `json:"state"`
	PID      int       `json:"pid"`
	Restarts int       `json:"restarts"`
	LastExit string    `json:"last_exit,omitempty"`
	Since    time.Time `json:"since"`
}

// child is one domain's process.
type child struct {
	name     string
	cfg      []byte
	cmd      *exec.Cmd
	done     chan struct{}
	waitErr  error
	pid      int
	started  time.Time
	since    time.Time
	restarts int
	fails    int
	lastExit string
	nextAt   time.Time
}

// stopAfter is how long a child gets to end after SIGTERM before it is killed.
const stopAfter = 10 * time.Second

// stableAfter is how long a child must run to count as healthy again: a child that
// dies sooner keeps its backoff.
const stableAfter = 60 * time.Second

// Daemon keeps one process per registered domain.
type Daemon struct {
	opts     Options
	children map[string]*child
}

// NewDaemon makes a daemon. The state directory is created when it runs.
func NewDaemon(o Options) *Daemon {
	if o.Interval <= 0 {
		o.Interval = 2 * time.Second
	}
	if o.Log == nil {
		o.Log = func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }
	}
	if o.Command == nil {
		o.Command = func(configPath string) *exec.Cmd {
			return exec.Command(o.Self, "-c", configPath)
		}
	}
	return &Daemon{opts: o, children: map[string]*child{}}
}

// Run reconciles the registry with the processes until ctx ends, then stops every process.
func (d *Daemon) Run(ctx context.Context) error {
	if err := os.MkdirAll(d.opts.State, 0o750); err != nil {
		return err
	}
	d.reconcile(time.Now())
	t := time.NewTicker(d.opts.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			for _, c := range d.children {
				d.stop(c)
			}
			d.writeStatus(time.Now())
			return nil
		case now := <-t.C:
			d.reconcile(now)
		}
	}
}

// reconcile makes the processes match the registry: it starts the new domains, restarts the
// ones whose configuration changed, stops the removed ones, and restarts the ones that died.
func (d *Daemon) reconcile(now time.Time) {
	entries, err := Load(d.opts.Registry)
	if err != nil {
		d.opts.Log("registry: %v (keeping the current domains)", err)
		d.writeStatus(now)
		return
	}
	wanted := map[string]Entry{}
	for _, e := range entries {
		if err := e.Validate(); err != nil {
			d.opts.Log("domain %q not started: %v", e.Domain, err)
			continue
		}
		wanted[e.Domain] = e
	}

	for name, c := range d.children {
		if _, ok := wanted[name]; !ok {
			d.stop(c)
			os.Remove(d.configPath(name))
			delete(d.children, name)
		}
	}

	for name, e := range wanted {
		cfg, err := renderConfig(e)
		if err != nil {
			d.opts.Log("domain %q: %v", name, err)
			continue
		}
		c := d.children[name]
		if c == nil {
			c = &child{name: name}
			d.children[name] = c
		}
		if c.cmd != nil && d.exited(c) {
			d.noteExit(c, now)
		}
		if c.cmd != nil && !bytes.Equal(c.cfg, cfg) {
			d.opts.Log("domain %q: configuration changed, restarting", name)
			d.stop(c)
		}
		c.cfg = cfg
		if c.cmd == nil && !now.Before(c.nextAt) {
			d.start(c, now)
		}
	}
	d.writeStatus(now)
}

func (d *Daemon) configPath(name string) string {
	return filepath.Join(d.opts.State, "domains", name+".yml")
}

func (d *Daemon) logPath(name string) string {
	return filepath.Join(d.opts.State, "logs", name+".log")
}

// start writes the domain's configuration and runs its process, with its output in the log.
func (d *Daemon) start(c *child, now time.Time) {
	cfgPath := d.configPath(c.name)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o750); err != nil {
		d.fail(c, now, err)
		return
	}
	if err := os.WriteFile(cfgPath, c.cfg, 0o600); err != nil {
		d.fail(c, now, err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(d.logPath(c.name)), 0o750); err != nil {
		d.fail(c, now, err)
		return
	}
	logFile, err := os.OpenFile(d.logPath(c.name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		d.fail(c, now, err)
		return
	}
	cmd := d.opts.Command(cfgPath)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	logFile.Close()
	if err != nil {
		d.fail(c, now, err)
		return
	}
	c.cmd = cmd
	c.pid = cmd.Process.Pid
	c.started = now
	c.since = now
	c.done = make(chan struct{})
	go func(cmd *exec.Cmd, done chan struct{}, c *child) {
		err := cmd.Wait()
		c.waitErr = err
		close(done)
	}(cmd, c.done, c)
	d.opts.Log("domain %q started (pid %d)", c.name, c.pid)
}

// fail records that a start did not work, and schedules the next try.
func (d *Daemon) fail(c *child, now time.Time, err error) {
	c.lastExit = err.Error()
	c.fails++
	c.nextAt = now.Add(backoff(c.fails))
	d.opts.Log("domain %q could not start: %v", c.name, err)
}

// exited reports whether the child's process has ended.
func (d *Daemon) exited(c *child) bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// noteExit records how a child ended and schedules its restart.
func (d *Daemon) noteExit(c *child, now time.Time) {
	c.cmd = nil
	c.restarts++
	if now.Sub(c.started) > stableAfter {
		c.fails = 0
	}
	c.fails++
	c.lastExit = "exit status 0"
	if c.waitErr != nil {
		c.lastExit = c.waitErr.Error()
	}
	c.nextAt = now.Add(backoff(c.fails))
	d.opts.Log("domain %q ended (%s); restarting in %s", c.name, c.lastExit, backoff(c.fails))
}

// stop ends a child: SIGTERM to its process group, then SIGKILL after stopAfter.
func (d *Daemon) stop(c *child) {
	if c.cmd == nil {
		return
	}
	if !d.exited(c) {
		syscall.Kill(-c.pid, syscall.SIGTERM)
		select {
		case <-c.done:
		case <-time.After(stopAfter):
			syscall.Kill(-c.pid, syscall.SIGKILL)
			<-c.done
		}
	}
	c.cmd = nil
	c.fails = 0
	c.nextAt = time.Time{}
}

// backoff is the wait before a restart: 2 s, doubling, at most a minute.
func backoff(fails int) time.Duration {
	if fails < 1 {
		return 0
	}
	shift := fails
	if shift > 5 {
		shift = 5
	}
	d := time.Duration(1<<shift) * time.Second
	if d > time.Minute {
		d = time.Minute
	}
	return d
}

// writeStatus records the state of every domain for `list`. It is written atomically.
func (d *Daemon) writeStatus(now time.Time) {
	var out []Status
	for name, c := range d.children {
		s := Status{Domain: name, Restarts: c.restarts, LastExit: c.lastExit, Since: c.since}
		switch {
		case c.cmd != nil && !d.exited(c):
			s.State = "running"
			s.PID = c.pid
		case c.cmd == nil && now.Before(c.nextAt):
			s.State = "backoff"
		default:
			s.State = "stopped"
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.opts.State, "status.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return
	}
	os.Rename(tmp, path)
}

// renderConfig is the configuration of one domain's client process: the same file the
// single-domain client reads.
func renderConfig(e Entry) ([]byte, error) {
	type fileConfig struct {
		Domain    string   `yaml:"domain"`
		APISecret string   `yaml:"api_secret"`
		ServerURL string   `yaml:"server_url"`
		ProxyPass []string `yaml:"proxy_pass"`
		CAFile    string   `yaml:"ca_file,omitempty"`
	}
	return yaml.Marshal(fileConfig{
		Domain:    e.Domain,
		APISecret: e.APISecret,
		ServerURL: e.ServerURL,
		ProxyPass: e.ProxyPass,
		CAFile:    e.CAFile,
	})
}
