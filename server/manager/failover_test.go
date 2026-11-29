package manager

import (
	"net/http"
	"testing"
	"time"
)

// A holder that stops answering is skipped: the visit goes to the next server that holds the
// domain. The entry server still believes the stopped holder is the freshest, as it does for the
// seconds before presence expires; its relay fails before the visitor is handed over, so the visit
// moves on to the other holder and succeeds.
func TestFailoverToAnotherHolder(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	first := startStack(t, stackOptions{db: database, bus: bus})
	defer first.close()
	second := startStack(t, stackOptions{db: database, bus: bus})
	defer second.close()
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	first.runClient(clientConfig{ProxyPass: localHTTP(t)})
	second.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the entry server to learn both holders", func() bool {
		return len(entry.manager.cluster.peersFor(testDomain, time.Now())) == 2
	})

	// The first holder's relay port stops answering, while its presence still arrives.
	first.close()
	entry.manager.cluster.observe(presenceMsg{Server: first.manager.cluster.advertise, Domain: testDomain, Sessions: 1}, time.Now().Add(time.Hour))

	c := entry.visitorClient(t, entry.caFile)
	status, body := func() (int, string) {
		resp, err := c.Get("https://localhost/hello")
		if err != nil {
			return 0, ""
		}
		defer resp.Body.Close()
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		return resp.StatusCode, string(buf[:n])
	}()
	if status != http.StatusOK || body != "hello from the local service" {
		t.Fatalf("visit through the entry server after the first holder stopped: %d %q", status, body)
	}
}

// When every holder is down, the visit is refused, and quickly: no holder is tried forever.
func TestAllHoldersDownRefusesQuickly(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	holder := startStack(t, stackOptions{db: database, bus: bus})
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	holder.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the entry server to learn the holder", func() bool {
		return len(entry.manager.cluster.peersFor(testDomain, time.Now())) == 1
	})
	holder.close()
	entry.manager.cluster.observe(presenceMsg{Server: holder.manager.cluster.advertise, Domain: testDomain, Sessions: 1}, time.Now().Add(time.Hour))

	status, took := visitWithin(t, entry, entry.visitorClient(t, entry.caFile), "/hello")
	if status == http.StatusOK {
		t.Fatal("a visit with every holder down was answered 200")
	}
	if took > relayTimeout+5*time.Second {
		t.Fatalf("the refusal took %v", took)
	}
}
