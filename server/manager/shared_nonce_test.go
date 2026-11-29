package manager

import (
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
)

// With the shared store, the replay is refused on the other server too, and the first request still
// passes. A replay with a different nonce is a different request and is accepted.
func TestSharedNonceStoreRefusesReplayAcrossServers(t *testing.T) {
	conn := newTestDB(t)
	if err := conn.AutoMigrate(&db.VisitorNonce{}); err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{"robot.example.com|alice": aliceSecret}
	first := signedManager(secrets)
	first.SetSharedNonceStore(conn)
	second := signedManager(secrets)
	second.SetSharedNonceStore(conn)

	req := signedRequest(t, "POST", "/order", "alice", aliceSecret, time.Now())
	if status, _ := first.visitorCheck("robot.example.com")(req, "10.0.0.9:1"); status != 0 {
		t.Fatalf("first server refused a valid request: %d", status)
	}
	replay := req.Clone(req.Context())
	replay.Header = req.Header.Clone()
	if status, _ := second.visitorCheck("robot.example.com")(replay, "10.0.0.9:1"); status != 401 {
		t.Fatalf("replay on the other server got %d, want 401", status)
	}
	fresh := signedRequest(t, "POST", "/order", "alice", aliceSecret, time.Now())
	if status, _ := second.visitorCheck("robot.example.com")(fresh, "10.0.0.9:1"); status != 0 {
		t.Fatalf("a new request on the other server got %d", status)
	}
}

// When the database cannot record a request, the request is refused: a replay cannot be ruled out.
func TestSignedRequestRefusedWhenTheSharedStoreIsDown(t *testing.T) {
	conn := newTestDB(t)
	if err := conn.AutoMigrate(&db.VisitorNonce{}); err != nil {
		t.Fatal(err)
	}
	m := signedManager(map[string]string{"robot.example.com|alice": aliceSecret})
	m.SetSharedNonceStore(conn)
	sqlDB, _ := conn.DB()
	sqlDB.Close()
	req := signedRequest(t, "POST", "/order", "alice", aliceSecret, time.Now())
	if status, _ := m.visitorCheck("robot.example.com")(req, "10.0.0.9:1"); status != 401 {
		t.Fatalf("with the store down, a valid request got %d, want 401", status)
	}
}
