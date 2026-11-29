package manager

import (
	"io"
	"testing"
	"time"
)

// Ready holders come before unready ones, whichever turn it is, so a visit does not start on an
// unready holder while a ready one exists.
func TestUnreadyHolderComesLast(t *testing.T) {
	c := &cluster{advertise: "entry:5051", peers: make(map[string]map[string]peerState)}
	now := time.Now()
	c.observe(presenceMsg{Server: "sick:5051", Domain: testDomain, Sessions: 1, Unready: true}, now)
	c.observe(presenceMsg{Server: "well:5051", Domain: testDomain, Sessions: 1}, now.Add(-time.Second))
	for i := 0; i < 5; i++ {
		order := c.candidatesFor(testDomain, now)
		if len(order) != 2 || order[0] != "well:5051" || order[1] != "sick:5051" {
			t.Fatalf("visit %d order %v, want the ready server first", i, order)
		}
	}
}

// Visits go to the ready holder while the other one is unready.
func TestVisitsAvoidAnUnreadyHolder(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	sick := startStack(t, stackOptions{db: database, bus: bus})
	defer sick.close()
	well := startStack(t, stackOptions{db: database, bus: bus})
	defer well.close()
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	sick.manager.SetHealth(func() bool { return false })
	sick.runClient(clientConfig{ProxyPass: namedHTTP(t, "sick")})
	well.runClient(clientConfig{ProxyPass: namedHTTP(t, "well")})
	waitFor(t, "the entry server to learn both holders", func() bool {
		return len(entry.manager.cluster.peersFor(testDomain, time.Now())) == 2
	})

	for i := 0; i < 10; i++ {
		c := entry.visitorClient(t, entry.caFile)
		c.Timeout = 10 * time.Second
		resp, err := c.Get("https://localhost/")
		if err != nil {
			t.Fatalf("visit %d: %v", i, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != "well" {
			t.Fatalf("visit %d went to %q, want the ready holder", i, body)
		}
	}
}

// When every holder is unready, visits are still served: a degraded server beats a refusal.
func TestAllHoldersUnreadyStillServe(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	holder := startStack(t, stackOptions{db: database, bus: bus})
	defer holder.close()
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	holder.manager.SetHealth(func() bool { return false })
	holder.runClient(clientConfig{ProxyPass: namedHTTP(t, "only")})
	waitFor(t, "the entry server to learn the holder", func() bool {
		return len(entry.manager.cluster.peersFor(testDomain, time.Now())) == 1
	})
	resp, body := getBody(t, entry.visitorClient(t, entry.caFile), "/")
	if resp.StatusCode != 200 || body != "only" {
		t.Fatalf("the only holder is unready: %d %q", resp.StatusCode, body)
	}
}
