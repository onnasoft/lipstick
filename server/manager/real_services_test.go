package manager

import (
	"fmt"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/config"
	"github.com/OnnaSoft/lipstick/server/db"
	"github.com/OnnaSoft/lipstick/server/subscriptions"
	"github.com/OnnaSoft/lipstick/server/testservices"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// The tests in this file run against a real PostgreSQL and a real NATS server, named in
// testservices/services.yml. They are skipped when a server they need is not configured there.
// PostgreSQL tests work in a schema of their own, created and dropped by the test, so the database
// keeps its tables. NATS tests use topics of their own.

func pgConfig(t *testing.T) config.DatabaseConfig {
	t.Helper()
	return testservices.PostgresConfig(t)
}

// pgDSN builds the connection string, with an optional schema in the search path.
func pgDSN(conf config.DatabaseConfig, schema string) string {
	dsn := fmt.Sprintf("host=%s port=%d user=%s dbname=%s sslmode=%s password=%s",
		conf.Host, conf.Port, conf.User, conf.Database, conf.SSLMode, conf.Password)
	if schema != "" {
		dsn += " search_path=" + schema
	}
	return dsn
}

func pgOpen(t *testing.T, conf config.DatabaseConfig, schema string) *gorm.DB {
	t.Helper()
	conn, err := gorm.Open(postgres.Open(pgDSN(conf, schema)), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := conn.DB(); err == nil {
			sqlDB.Close()
		}
	})
	return conn
}

// pgSchema creates a schema with the tables the cluster needs, and drops it when the test ends.
// It returns a handle in that schema; more handles come from pgOpen with the same name.
func pgSchema(t *testing.T, conf config.DatabaseConfig) (string, *gorm.DB) {
	t.Helper()
	name := fmt.Sprintf("lip_rt_%d", time.Now().UnixNano())
	root := pgOpen(t, conf, "")
	if err := root.Exec("CREATE SCHEMA " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec("DROP SCHEMA " + name + " CASCADE") })
	conn := pgOpen(t, conf, name)
	if err := conn.AutoMigrate(&db.Domain{}, &db.DailyConsumption{}, &db.RequestLogEntry{}, &db.VisitorUser{}, &db.VisitorToken{}, &db.NodeStatus{}); err != nil {
		t.Fatal(err)
	}
	return name, conn
}

// natsBusFor connects to the NATS server named in testservices/services.yml.
func natsBusFor(t *testing.T) natsBus {
	t.Helper()
	url := testservices.NatsServer(t).URL
	mgr, err := subscriptions.NewSubscriptionManager(config.NatsConfig{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	return natsBus{mgr: mgr}
}

// --- PostgreSQL ---

// The cluster state is the same from any server, as on SQLite, when the servers share PostgreSQL.
func TestPostgresClusterStateFromAnyServer(t *testing.T) {
	conf := pgConfig(t)
	schema, nodeA := pgSchema(t, conf)
	nodeB := pgOpen(t, conf, schema)
	adminOnB := pgOpen(t, conf, schema)
	now := time.Now()

	if err := PublishNodeStatus(nodeA, "a/:5051", []DomainStats{
		{Domain: "app.example.com", Status: "active", Clients: 1, ActiveSessions: 2, BytesSinceStart: 100, IntranetPorts: []string{"5105/tcp"}},
		{Domain: "api.example.com", Status: "idle", Clients: 0, BytesSinceStart: 7},
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := PublishNodeStatus(nodeB, "b/:5051", []DomainStats{
		{Domain: "app.example.com", Status: "idle", Clients: 1, ActiveSessions: 1, BytesSinceStart: 50, IntranetPorts: []string{"5106/tcp", "5105/tcp"}},
	}, now); err != nil {
		t.Fatal(err)
	}
	fromA, err := ReadClusterStatus(nodeA, now)
	if err != nil {
		t.Fatal(err)
	}
	fromAdminOnB, err := ReadClusterStatus(adminOnB, now)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromA, fromAdminOnB) {
		t.Fatalf("two servers answer differently:\n%+v\n%+v", fromA, fromAdminOnB)
	}
	if len(fromA) != 2 || fromA[0].Domain != "api.example.com" {
		t.Fatalf("domains: %+v", fromA)
	}
	app := fromA[1]
	if app.Clients != 2 || app.ActiveSessions != 3 || app.BytesSinceStart != 150 {
		t.Fatalf("totals for app: %+v", app)
	}
	if !reflect.DeepEqual(app.IntranetPorts, []string{"5105/tcp", "5106/tcp"}) {
		t.Fatalf("ports: %v", app.IntranetPorts)
	}
}

// A server that stops reporting drops out of the totals on PostgreSQL too.
func TestPostgresSilentServerDropsOut(t *testing.T) {
	conf := pgConfig(t)
	_, conn := pgSchema(t, conf)
	then := time.Now().Add(-NodeStatusFreshness - time.Second)
	if err := PublishNodeStatus(conn, "gone/:5051", []DomainStats{{Domain: "x.example.com", Status: "active", Clients: 3}}, then); err != nil {
		t.Fatal(err)
	}
	got, err := ReadClusterStatus(conn, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("a silent server still counts: %+v", got)
	}
}

// The request history is in PostgreSQL, so a server that restarts reads back what the earlier
// one recorded, newest first, with the filters working.
func TestPostgresRequestHistorySurvivesRestart(t *testing.T) {
	conf := pgConfig(t)
	schema, writer := pgSchema(t, conf)
	base := time.Now().Add(-time.Minute)
	if err := NewGormRequestStore(writer).SaveBatch([]RequestRecord{
		{Time: base, Domain: "app.example.com", Port: 5050, Method: "GET", Path: "/old", Status: 200},
		{Time: base.Add(10 * time.Second), Domain: "app.example.com", Port: 5050, Method: "POST", Path: "/new", Status: 201},
		{Time: base.Add(5 * time.Second), Domain: "api.example.com", Port: 5050, Method: "GET", Path: "/other", Status: 404},
	}); err != nil {
		t.Fatal(err)
	}

	// A new connection, as after a restart.
	restarted := pgOpen(t, conf, schema)
	m := &Manager{persist: &persister{store: NewGormRequestStore(restarted)}}
	got, err := m.RecentRequests(RequestQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Path != "/new" || got[2].Path != "/old" {
		t.Fatalf("not newest first after restart: %+v", got)
	}
	only, err := m.RecentRequests(RequestQuery{Domain: "api.example.com", Limit: 10})
	if err != nil || len(only) != 1 || only[0].Path != "/other" {
		t.Fatalf("domain filter: %+v %v", only, err)
	}
}

// PostgreSQL that is down is an error to the caller, not a silent loss: the request history
// reports it, and writing fails rather than pretending the records were kept.
func TestPostgresDownIsAnErrorNotASilentLoss(t *testing.T) {
	conf := pgConfig(t)
	schema, _ := pgSchema(t, conf)
	conn := pgOpen(t, conf, schema)
	sqlDB, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.Close()

	store := NewGormRequestStore(conn)
	if err := store.SaveBatch([]RequestRecord{{Time: time.Now(), Domain: "x", Method: "GET", Path: "/", Status: 200}}); err == nil {
		t.Fatal("a closed database accepted the record")
	}
	m := &Manager{persist: &persister{store: store}}
	if _, err := m.RecentRequests(RequestQuery{Limit: 10}); err == nil {
		t.Fatal("a closed database answered the history")
	}
}

// --- NATS ---

// A message published on the presence bus reaches its subscriber through the real NATS server.
func TestNATSPresenceRoundTrip(t *testing.T) {
	bus := natsBusFor(t)
	topic := fmt.Sprintf("lipstick.test.%d", time.Now().UnixNano())
	got := make(chan []byte, 1)
	if err := bus.SubscribeBroadcast(topic, func(data []byte) { got <- data }); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(topic, []byte("hello cluster")); err != nil {
		t.Fatal(err)
	}
	select {
	case data := <-got:
		if string(data) != "hello cluster" {
			t.Fatalf("got %q", data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("message never arrived through NATS")
	}
}

// NATS goes down and comes back, as in a restart of the server that holds it. The bus reports it
// is not connected while it is down, and then the same subscription receives again without any
// new subscribe. It needs the NATS container named in services.yml (nats.container).
func TestNATSDownAndBackRecovers(t *testing.T) {
	container := testservices.NatsServer(t).Container
	if container == "" {
		t.Skip("no nats container in services.yml")
	}
	bus := natsBusFor(t)
	topic := fmt.Sprintf("lipstick.test.recover.%d", time.Now().UnixNano())
	got := make(chan []byte, 8)
	if err := bus.SubscribeBroadcast(topic, func(data []byte) { got <- data }); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(topic, []byte("before")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first message", func() bool {
		select {
		case d := <-got:
			return string(d) == "before"
		default:
			return false
		}
	})

	docker := func(verb string) {
		if out, err := exec.Command("docker", verb, container).CombinedOutput(); err != nil {
			t.Fatalf("docker %s %s: %v %s", verb, container, err, out)
		}
	}
	docker("stop")
	restarted := false
	defer func() {
		if !restarted {
			exec.Command("docker", "start", container).Run()
		}
	}()
	waitFor(t, "bus to report it is down", func() bool { return !bus.Connected() })

	docker("start")
	restarted = true
	waitFor(t, "bus to reconnect", func() bool { return bus.Connected() })
	if err := bus.Publish(topic, []byte("after")); err != nil {
		t.Fatalf("publish after reconnect: %v", err)
	}
	waitFor(t, "message after the restart on the same subscription", func() bool {
		for {
			select {
			case d := <-got:
				if string(d) == "after" {
					return true
				}
			default:
				return false
			}
		}
	})
}

// waitFor polls cond for up to 30 seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Without a NATS server a cluster cannot start: the connection fails with an error, at once.
func TestNATSUnreachableIsAnError(t *testing.T) {
	if _, err := subscriptions.NewSubscriptionManager(config.NatsConfig{URL: "nats://127.0.0.1:1"}); err == nil {
		t.Fatal("a server that is not there accepted the connection")
	}
}

// After the bus is closed, publishing is an error and the bus reports it is not connected.
func TestNATSClosedBusRefusesPublish(t *testing.T) {
	url := testservices.NatsServer(t).URL
	mgr, err := subscriptions.NewSubscriptionManager(config.NatsConfig{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	bus := natsBus{mgr: mgr}
	mgr.Close()
	if bus.Connected() {
		t.Fatal("closed bus reports itself connected")
	}
	if err := bus.Publish("lipstick.test.closed", []byte("x")); err == nil {
		t.Fatal("publish on a closed bus succeeded")
	}
}

// --- The whole cluster: two servers on real PostgreSQL and real NATS ---

// A visitor reaches the service through the second server, which learns of the first one over NATS
// and stores the state in PostgreSQL. When the first server stops, the second stops routing to it.
func TestRealClusterOnPostgresAndNATS(t *testing.T) {
	conf := pgConfig(t)
	bus := natsBusFor(t)
	saved := presenceEvery
	presenceEvery = 100 * time.Millisecond
	defer func() { presenceEvery = saved }()

	_, database := pgSchema(t, conf)
	a := startStack(t, stackOptions{db: database, bus: bus})
	b := startStack(t, stackOptions{db: database, bus: bus})
	defer b.close()

	a.runClient(clientConfig{ProxyPass: localHTTP(t)})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := b.manager.cluster.peerFor(testDomain, time.Now()); ok {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, ok := b.manager.cluster.peerFor(testDomain, time.Now()); !ok {
		t.Fatal("the second server never learned about the first one over NATS")
	}

	c := b.visitorClient(t, b.caFile)
	resp, body := getBody(t, c, "/hello")
	if resp.StatusCode != 200 || body != "hello from the local service" {
		t.Fatalf("visit through the second server: %d %q", resp.StatusCode, body)
	}

	// The first server stops in a planned way: it announces that it leaves, and the second server
	// stops routing to it at once, without waiting for the presence to expire.
	// This is what a planned shutdown does: announce, then close the manager (its hubs stop and
	// the client is dropped), then the listeners.
	a.manager.Close()
	a.close()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := b.manager.cluster.peerFor(testDomain, time.Now()); !ok {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, ok := b.manager.cluster.peerFor(testDomain, time.Now()); ok {
		t.Fatal("the second server still routes to a stopped server")
	}
	resp, _ = getBody(t, c, "/hello")
	if resp.StatusCode == 200 {
		t.Fatal("a visit still reached the stopped server's service")
	}
}

// PostgreSQL goes down and comes back, as in a restart of the database. While it is down the
// history answers with an error, and once it is back the same server reads and writes again
// without being restarted. It needs the PostgreSQL container named in services.yml (postgres.container).
func TestPostgresDownAndBackRecovers(t *testing.T) {
	container := testservices.PostgresServer(t).Container
	if container == "" {
		t.Skip("no postgres container in services.yml")
	}
	conf := pgConfig(t)
	_, conn := pgSchema(t, conf)
	store := NewGormRequestStore(conn)
	m := &Manager{persist: &persister{store: store}}
	if err := store.SaveBatch([]RequestRecord{{Time: time.Now(), Domain: "x", Method: "GET", Path: "/before", Status: 200}}); err != nil {
		t.Fatal(err)
	}

	docker := func(verb string) {
		if out, err := exec.Command("docker", verb, container).CombinedOutput(); err != nil {
			t.Fatalf("docker %s %s: %v %s", verb, container, err, out)
		}
	}
	docker("stop")
	restarted := false
	defer func() {
		if !restarted {
			exec.Command("docker", "start", container).Run()
		}
	}()
	if _, err := m.RecentRequests(RequestQuery{Limit: 10}); err == nil {
		t.Fatal("history answered while PostgreSQL was down")
	}

	docker("start")
	restarted = true
	// The pool holds connections that died with the server; the first attempts may fail and
	// then the pool opens new ones. The server must recover without a restart of its own.
	waitFor(t, "PostgreSQL to answer again", func() bool {
		got, err := m.RecentRequests(RequestQuery{Limit: 10})
		return err == nil && len(got) >= 1
	})
	if err := store.SaveBatch([]RequestRecord{{Time: time.Now(), Domain: "x", Method: "GET", Path: "/after", Status: 200}}); err != nil {
		t.Fatalf("write after the restart: %v", err)
	}
}

// A server that crashes gives no notice. Its presence stops, and the other server keeps routing to
// it until the presence expires, then stops. The test checks both edges: still routed inside the
// window, not routed after it. The crashing server has its own NATS connection, which is closed
// without any announcement.
func TestRealClusterCrashExpiresPresence(t *testing.T) {
	conf := pgConfig(t)
	url := testservices.NatsServer(t).URL
	saved := presenceEvery
	presenceEvery = 100 * time.Millisecond
	defer func() { presenceEvery = saved }()

	_, database := pgSchema(t, conf)
	crashing, err := subscriptions.NewSubscriptionManager(config.NatsConfig{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	a := startStack(t, stackOptions{db: database, bus: natsBus{mgr: crashing}})
	defer a.close()
	b := startStack(t, stackOptions{db: database, bus: natsBusFor(t)})
	defer b.close()

	a.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "b to learn of a", func() bool {
		_, ok := b.manager.cluster.peerFor(testDomain, time.Now())
		return ok
	})
	c := b.visitorClient(t, b.caFile)
	if resp, body := getBody(t, c, "/hello"); resp.StatusCode != 200 || body != "hello from the local service" {
		t.Fatalf("before the crash: %d %q", resp.StatusCode, body)
	}

	// The crash: no announcement, presence simply stops.
	crashedAt := time.Now()
	crashing.Close()

	// Inside the window the peer is still listed (presence was seen moments ago).
	time.Sleep(presenceTTL / 2)
	if _, ok := b.manager.cluster.peerFor(testDomain, time.Now()); !ok {
		t.Fatalf("peer dropped after %v, before the presence TTL %v", time.Since(crashedAt), presenceTTL)
	}

	// After the window it is gone.
	deadline := crashedAt.Add(presenceTTL + 5*time.Second)
	for time.Now().Before(deadline) {
		if _, ok := b.manager.cluster.peerFor(testDomain, time.Now()); !ok {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	dropped := time.Since(crashedAt)
	if _, ok := b.manager.cluster.peerFor(testDomain, time.Now()); ok {
		t.Fatalf("peer still listed %v after the crash, the TTL is %v", dropped, presenceTTL)
	}
	// The TTL runs from the last presence message the peer received, which can be up to one
	// presenceEvery before the crash, so the earliest legitimate drop is TTL minus that interval.
	if dropped < presenceTTL-presenceEvery {
		t.Fatalf("peer dropped after %v, earlier than the TTL %v allows", dropped, presenceTTL)
	}
	t.Logf("crashed server dropped out after %v (TTL %v)", dropped.Round(100*time.Millisecond), presenceTTL)
}

// The domain change crosses real NATS: the change made on one server disconnects the client on
// another, and the other server reads the record from PostgreSQL as it is now.
func TestRealClusterDomainChangeOnPostgresAndNATS(t *testing.T) {
	conf := pgConfig(t)
	_, database := pgSchema(t, conf)
	changer := startStack(t, stackOptions{db: database, bus: natsBusFor(t)})
	defer changer.close()
	other := startStack(t, stackOptions{db: database, bus: natsBusFor(t)})
	defer other.close()

	other.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the client to connect to the second server", func() bool { return len(listedClientIDs(other.manager)) == 1 })
	before := listedClientIDs(other.manager)[0]

	if err := database.Model(&db.Domain{}).Where("name = ?", testDomain).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}
	changer.manager.DomainChanged(testDomain)

	// The old client is dropped. It cannot come back: the domain is disabled, so its reconnects
	// are refused, which shows the second server reads the new state.
	waitFor(t, "the second server's client to be dropped", func() bool {
		ids := listedClientIDs(other.manager)
		return len(ids) == 0 || ids[0] != before
	})
	waitFor(t, "the second server to read the disabled domain", func() bool {
		d, err := other.auth.GetDomain(testDomain)
		return err == nil && d.Disabled
	})
	waitFor(t, "the reconnect to be refused as disabled", func() bool {
		return len(listedClientIDs(other.manager)) == 0
	})
}
