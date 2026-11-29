package manager

import (
	"errors"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
)

// listedClientIDs lists the IDs of the clients connected to m for the test domain.
func listedClientIDs(m *Manager) []uint64 {
	list, _ := m.ConnectedClients(testDomain, time.Second)
	ids := make([]uint64, 0, len(list))
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	return ids
}

// A domain change made on one server disconnects the clients of every server. The client is on
// the second server; the change is made on the first. The second server's client must be dropped
// and come back (a new client ID on that server).
func TestDomainChangeDisconnectsClientsOnEveryServer(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	changer := startStack(t, stackOptions{db: database, bus: bus})
	defer changer.close()
	other := startStack(t, stackOptions{db: database, bus: bus})
	defer other.close()

	other.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the client to connect to the second server", func() bool { return len(listedClientIDs(other.manager)) == 1 })
	before := listedClientIDs(other.manager)[0]

	changer.manager.DomainChanged(testDomain)

	waitFor(t, "the second server's client to be replaced", func() bool {
		ids := listedClientIDs(other.manager)
		return len(ids) == 1 && ids[0] != before
	})
}

// The other server also forgets its cached record, so the reconnecting client is checked against
// the database as it is now, not against what it read before the change.
func TestDomainChangeMakesOtherServersReadTheNewRecord(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	changer := startStack(t, stackOptions{db: database, bus: bus})
	defer changer.close()
	other := startStack(t, stackOptions{db: database, bus: bus})
	defer other.close()

	// The other server reads the record, so it is cached there.
	if d, err := other.auth.GetDomain(testDomain); err != nil || d.Disabled {
		t.Fatalf("before: %+v %v", d, err)
	}
	// The change is made in the database on the changing server, and announced.
	if err := database.Model(&db.Domain{}).Where("name = ?", testDomain).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}
	changer.manager.DomainChanged(testDomain)

	waitFor(t, "the other server to read the disabled domain", func() bool {
		d, err := other.auth.GetDomain(testDomain)
		return err == nil && d.Disabled
	})
}

// If the announcement cannot be published, the changing server still drops its own clients. The
// other server is not reached, which is the gap the cluster has when NATS is down at the time.
func TestDomainChangeStillDropsLocalClientsWhenNATSIsDown(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	changer := startStack(t, stackOptions{db: database, bus: failingDomainBus{bus}})
	defer changer.close()
	other := startStack(t, stackOptions{db: database, bus: bus})
	defer other.close()

	changer.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the client on the changing server", func() bool { return len(listedClientIDs(changer.manager)) == 1 })
	before := listedClientIDs(changer.manager)[0]

	other.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the client on the other server", func() bool { return len(listedClientIDs(other.manager)) == 1 })
	otherBefore := listedClientIDs(other.manager)[0]

	changer.manager.DomainChanged(testDomain) // must not panic, and must not block

	waitFor(t, "the changing server's client to be replaced", func() bool {
		ids := listedClientIDs(changer.manager)
		return len(ids) == 1 && ids[0] != before
	})
	// Nothing reached the other server, so its client is untouched.
	time.Sleep(300 * time.Millisecond)
	if ids := listedClientIDs(other.manager); len(ids) != 1 || ids[0] != otherBefore {
		t.Fatalf("the other server changed its clients without the announcement: %v (was %d)", ids, otherBefore)
	}
}

// failingDomainBus publishes nothing: the domain announcement fails, as when NATS is unreachable.
type failingDomainBus struct{ *memBus }

func (b failingDomainBus) Publish(topic string, data []byte) error {
	if topic == domainSubject {
		return errors.New("nats unreachable")
	}
	return b.memBus.Publish(topic, data)
}
