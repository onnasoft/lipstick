package manager

import (
	"net/http"
	"testing"
	"time"
)

// visitWithin sends one visit and reports its status and how long it took. A connection the server
// closes without an answer counts as status 0: it is a refusal too.
func visitWithin(t *testing.T, st *stack, c *http.Client, path string) (int, time.Duration) {
	t.Helper()
	start := time.Now()
	resp, err := c.Get("https://" + testDomain + path)
	took := time.Since(start)
	if err != nil {
		return 0, took
	}
	resp.Body.Close()
	return resp.StatusCode, took
}

// Two servers that each believe the other holds the domain, and neither holds a client, must not
// pass a visitor back and forth. A relayed visitor is served by the peer's own sessions or refused;
// it is never routed a second time. The visit ends with a refusal, quickly.
func TestRoutingDoesNotBounceBetweenServers(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	a := startStack(t, stackOptions{db: database, bus: bus})
	defer a.close()
	b := startStack(t, stackOptions{db: database, bus: bus})
	defer b.close()

	// Stale presence in both directions: each server remembers the other as the holder.
	now := time.Now()
	a.manager.cluster.observe(presenceMsg{Server: b.manager.cluster.advertise, Domain: testDomain, Sessions: 1}, now)
	b.manager.cluster.observe(presenceMsg{Server: a.manager.cluster.advertise, Domain: testDomain, Sessions: 1}, now)

	status, took := visitWithin(t, a, a.visitorClient(t, a.caFile), "/hello")
	if status == http.StatusOK {
		t.Fatal("a visit with no client anywhere was answered 200")
	}
	if took > 10*time.Second {
		t.Fatalf("the visit took %v: the servers may be passing it between themselves", took)
	}
}

// A visitor that enters through a third server reaches the client on the first, with the second
// server only in between: the routing is per visit, not per pair of servers.
func TestVisitorReachesClientThroughThreeServers(t *testing.T) {
	saved := presenceEvery
	presenceEvery = 100 * time.Millisecond
	defer func() { presenceEvery = saved }()

	database := newTestDB(t)
	bus := newMemBus()
	client := startStack(t, stackOptions{db: database, bus: bus})
	defer client.close()
	middle := startStack(t, stackOptions{db: database, bus: bus})
	defer middle.close()
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	client.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the entry server to learn the client's server", func() bool {
		_, ok := entry.manager.cluster.peerFor(testDomain, time.Now())
		return ok
	})

	resp, body := getBody(t, entry.visitorClient(t, entry.caFile), "/hello")
	if resp.StatusCode != http.StatusOK || body != "hello from the local service" {
		t.Fatalf("visit through the entry server: %d %q", resp.StatusCode, body)
	}
}

// A peer that stops after it was chosen must not hold the visit: the visitor gets a refusal within
// the relay timeout, and the next visit does not wait on the dead peer's session.
func TestVisitToStoppedPeerIsRefusedPromptly(t *testing.T) {
	saved := presenceEvery
	presenceEvery = 100 * time.Millisecond
	defer func() { presenceEvery = saved }()

	database := newTestDB(t)
	bus := newMemBus()
	holder := startStack(t, stackOptions{db: database, bus: bus})
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	holder.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the entry server to learn the holder", func() bool {
		_, ok := entry.manager.cluster.peerFor(testDomain, time.Now())
		return ok
	})
	c := entry.visitorClient(t, entry.caFile)
	if status, _ := visitWithin(t, entry, c, "/hello"); status != http.StatusOK {
		t.Fatalf("before the stop: %d", status)
	}

	// The holder goes away without a word: no announcement, no presence any more.
	holder.manager.Close()
	holder.close()

	status, took := visitWithin(t, entry, c, "/hello")
	if status == http.StatusOK {
		t.Fatal("a visit reached a stopped server")
	}
	if took > relayTimeout+5*time.Second {
		t.Fatalf("the refusal took %v, longer than the relay timeout %v", took, relayTimeout)
	}
}
