package manager

import (
	"net/http"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
)

// A domain's rules are the same whichever server a visitor enters: the entry server reads them from
// the shared database and applies them before it routes, so a disabled domain answers 503 from any
// server, not only from the one that holds the client.
func TestDisabledDomainAnswers503FromAnyServer(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	holder := startStack(t, stackOptions{db: database, bus: bus})
	defer holder.close()
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	holder.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the entry server to learn the holder", func() bool {
		_, ok := entry.manager.cluster.peerFor(testDomain, time.Now())
		return ok
	})

	if err := database.Model(&db.Domain{}).Where("name = ?", testDomain).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}
	holder.manager.DomainChanged(testDomain)

	c := entry.visitorClient(t, entry.caFile)
	status, _ := visitWithin(t, entry, c, "/hello")
	if status != http.StatusServiceUnavailable {
		t.Fatalf("visitor through the entry server of a disabled domain: %d, want 503", status)
	}
}

// The allowed networks of a domain are enforced on the server the visitor enters, with the client
// on another server: a source outside the networks is refused there, and nothing is relayed.
func TestNetworkRuleIsEnforcedOnTheEntryServer(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	holder := startStack(t, stackOptions{db: database, bus: bus})
	defer holder.close()
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	holder.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the entry server to learn the holder", func() bool {
		_, ok := entry.manager.cluster.peerFor(testDomain, time.Now())
		return ok
	})

	// Only 10.0.0.0/8 may come in; the test visitor is on 127.0.0.1.
	if err := database.Model(&db.Domain{}).Where("name = ?", testDomain).Update("allowed_cidrs", "10.0.0.0/8").Error; err != nil {
		t.Fatal(err)
	}
	c := entry.visitorClient(t, entry.caFile)
	status, _ := visitWithin(t, entry, c, "/hello")
	if status == http.StatusOK {
		t.Fatal("a source outside the allowed networks was served through the entry server")
	}
}
