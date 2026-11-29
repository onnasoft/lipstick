package manager

import (
	"io"
	"net/http"
	"testing"
	"time"
)

// crash stops a server the way a dead process does for the network: its tunnel clients are cut, no
// leaving is announced, and its presence stops, so the others drop it after the TTL. It is not an
// exact copy of a crash: closing the stack also saves the traffic counters, which a dead process
// would not. What a crash loses is bounded by the save interval (see the product notes).
func crash(st *stack) {
	st.manager.hubs.Range(func(key, value any) bool {
		st.manager.hubs.Delete(key)
		value.(*NetworkHub).stop()
		return true
	})
	st.proxy.Close()
	st.close()
}

func visitBody(t *testing.T, st *stack) (int, string) {
	t.Helper()
	c := st.visitorClient(t, st.caFile)
	c.Timeout = 10 * time.Second
	resp, err := c.Get("https://localhost/")
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// The service comes back after its server crashes: visits fail while the only holder is down, and a
// replacement server that takes the client serves them again, without the entry server being
// restarted. The stale presence of the crashed server is passed over on the way.
func TestServiceRecoversAfterHolderCrash(t *testing.T) {
	saved := presenceEvery
	presenceEvery = 100 * time.Millisecond
	defer func() { presenceEvery = saved }()

	database := newTestDB(t)
	bus := newMemBus()
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()
	holder := startStack(t, stackOptions{db: database, bus: bus})

	holder.runClient(clientConfig{ProxyPass: namedHTTP(t, "original")})
	waitFor(t, "the entry server to learn the holder", func() bool {
		return len(entry.manager.cluster.peersFor(testDomain, time.Now())) == 1
	})
	if status, body := visitBody(t, entry); status != http.StatusOK || body != "original" {
		t.Fatalf("before the crash: %d %q", status, body)
	}

	crash(holder)
	if status, _ := visitBody(t, entry); status == http.StatusOK {
		t.Fatal("a visit was served by a crashed server")
	}
	// The entry server forgets the crashed server once its presence is older than presenceTTL.
	crashedAt := time.Now()
	waitFor(t, "the entry server to forget the crashed server", func() bool {
		return len(entry.manager.cluster.peersFor(testDomain, time.Now())) == 0
	})
	if took := time.Since(crashedAt); took > presenceTTL+5*time.Second {
		t.Fatalf("the crashed server was still listed after %v", took)
	}

	replacement := startStack(t, stackOptions{db: database, bus: bus})
	defer replacement.close()
	replacement.runClient(clientConfig{ProxyPass: namedHTTP(t, "replacement")})
	waitFor(t, "the entry server to learn the replacement", func() bool {
		for _, p := range entry.manager.cluster.peersFor(testDomain, time.Now()) {
			if p == replacement.manager.cluster.advertise {
				return true
			}
		}
		return false
	})
	if status, body := visitBody(t, entry); status != http.StatusOK || body != "replacement" {
		t.Fatalf("after the replacement came up: %d %q", status, body)
	}
}
