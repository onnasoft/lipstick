package manager

import (
	"testing"
	"time"
)

// A tunnel client connected to the second server is discovered by the first, through the shared
// database: the first lists it with the second as its server, and does not count it as its own.
func TestActiveClientDiscoveryAcrossServers(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	a := startStack(t, stackOptions{db: database, bus: bus})
	defer a.close()
	b := startStack(t, stackOptions{db: database, bus: bus})
	defer b.close()

	a.manager.StartNodeStatus(database, "server-a:5051")
	defer a.manager.stopNodeStatus()
	b.manager.StartNodeStatus(database, "server-b:5051")
	defer b.manager.stopNodeStatus()

	b.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the client to connect to the second server", func() bool { return len(listedClientIDs(b.manager)) == 1 })

	waitFor(t, "the first server to discover the client", func() bool {
		rows, err := a.manager.ClusterClients(testDomain)
		return err == nil && len(rows) == 1
	})
	rows, _ := a.manager.ClusterClients(testDomain)
	if rows[0].Node != "server-b:5051" {
		t.Fatalf("the client is listed on %q, want server-b:5051", rows[0].Node)
	}
	if rows[0].IP == "" {
		t.Fatal("the client has no address in the list")
	}
}

// Without a status database the listing says so, rather than answering with an empty list.
func TestClusterClientsNeedThePublishedStatus(t *testing.T) {
	m := &Manager{}
	if _, err := m.ClusterClients(testDomain); err == nil {
		t.Fatal("a server that publishes no status answered with a list")
	}
	_ = time.Second
}
