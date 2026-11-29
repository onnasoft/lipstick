package manager

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func clusterClientsDB(t *testing.T) *gorm.DB {
	t.Helper()
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "clients.db")), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.AutoMigrate(&db.NodeClient{}); err != nil {
		t.Fatal(err)
	}
	return conn
}

// Each server publishes its own clients, and a reader on any server sees all of them, with the
// server they are connected to.
func TestClusterClientsFromEveryServer(t *testing.T) {
	conn := clusterClientsDB(t)
	now := time.Now()
	if err := PublishNodeClients(conn, "a:5051", []db.NodeClient{
		{Domain: "robot.example.com", ClientID: 1, Address: "203.0.113.7:51422", IP: "203.0.113.7", ConnectedAt: now},
		{Domain: "robot.example.com", ClientID: 2, Address: "203.0.113.8:40000", IP: "203.0.113.8", ConnectedAt: now},
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := PublishNodeClients(conn, "b:5051", []db.NodeClient{
		{Domain: "robot.example.com", ClientID: 1, Address: "198.51.100.4:33000", IP: "198.51.100.4", ConnectedAt: now},
	}, now); err != nil {
		t.Fatal(err)
	}
	got, err := ReadClusterClients(conn, "robot.example.com", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("clients seen: %+v", got)
	}
	nodes := map[string]int{}
	for _, c := range got {
		nodes[c.Node]++
	}
	if nodes["a:5051"] != 2 || nodes["b:5051"] != 1 {
		t.Fatalf("clients per server: %v", nodes)
	}
}

// A server's report replaces its earlier list: a client that left drops out at once.
func TestClusterClientsReplacedOnEachReport(t *testing.T) {
	conn := clusterClientsDB(t)
	now := time.Now()
	PublishNodeClients(conn, "a:5051", []db.NodeClient{
		{Domain: "robot.example.com", ClientID: 1, Address: "x:1", IP: "x", ConnectedAt: now},
		{Domain: "robot.example.com", ClientID: 2, Address: "y:1", IP: "y", ConnectedAt: now},
	}, now)
	PublishNodeClients(conn, "a:5051", []db.NodeClient{
		{Domain: "robot.example.com", ClientID: 2, Address: "y:1", IP: "y", ConnectedAt: now},
	}, now)
	got, _ := ReadClusterClients(conn, "", now)
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("after the second report: %+v", got)
	}
}

// A server that stops reporting drops out after the freshness window, and removing its list (on
// shutdown) takes its clients out at once.
func TestSilentServerClientsDropOut(t *testing.T) {
	conn := clusterClientsDB(t)
	old := time.Now().Add(-NodeStatusFreshness - time.Second)
	PublishNodeClients(conn, "gone:5051", []db.NodeClient{
		{Domain: "robot.example.com", ClientID: 1, Address: "x:1", IP: "x", ConnectedAt: old},
	}, old)
	if got, _ := ReadClusterClients(conn, "", time.Now()); len(got) != 0 {
		t.Fatalf("a silent server still lists clients: %+v", got)
	}

	now := time.Now()
	PublishNodeClients(conn, "left:5051", []db.NodeClient{
		{Domain: "robot.example.com", ClientID: 1, Address: "x:1", IP: "x", ConnectedAt: now},
	}, now)
	PublishNodeClients(conn, "left:5051", nil, now)
	if got, _ := ReadClusterClients(conn, "", now); len(got) != 0 {
		t.Fatalf("a server that left still lists clients: %+v", got)
	}
}
