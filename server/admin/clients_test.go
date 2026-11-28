package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/manager"
)

// fakeClients lists one fixed client and records the disconnections asked for.
type fakeClients struct {
	list   []manager.ClientInfo
	kicked []uint64
}

func (f *fakeClients) ConnectedClients(domain string, _ time.Duration) ([]manager.ClientInfo, bool) {
	return f.list, true
}
func (f *fakeClients) DisconnectClient(domain string, id uint64, _ time.Duration) bool {
	for _, c := range f.list {
		if c.ID == id {
			f.kicked = append(f.kicked, id)
			return true
		}
	}
	return false
}

func clientsAdmin(t *testing.T) (*Admin, *fakeClients) {
	t.Helper()
	a, _ := lifecycleAdmin("robot.example.com")
	fc := &fakeClients{list: []manager.ClientInfo{
		{ID: 7, Address: "203.0.113.7:51422", IP: "203.0.113.7", ConnectedAt: time.Now()},
	}}
	a.SetClientControl(fc)
	return a, fc
}

// The client list shows the connected clients with their ID and address.
func TestListClientsShowsConnectedClients(t *testing.T) {
	a, _ := clientsAdmin(t)
	rec := request(a, http.MethodGet, "/domains/robot.example.com/clients", "", authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"id":7`) || !strings.Contains(body, "203.0.113.7:51422") || !strings.Contains(body, `"ip":"203.0.113.7"`) {
		t.Fatalf("client missing from the list: %s", body)
	}
}

func TestListClientsUnknownDomainIs404(t *testing.T) {
	a, _ := clientsAdmin(t)
	if rec := request(a, http.MethodGet, "/domains/nope.example.com/clients", "", authed()); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown domain: %d, want 404", rec.Code)
	}
}

// Disconnecting a listed client asks the manager to close it, and is audited with the client.
func TestDisconnectClientIsAuditedAndCloses(t *testing.T) {
	a, fc := clientsAdmin(t)
	rec := request(a, http.MethodPost, "/domains/robot.example.com/clients/7/disconnect", "", authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body.String())
	}
	if len(fc.kicked) != 1 || fc.kicked[0] != 7 {
		t.Fatalf("manager asked to close %v, want [7]", fc.kicked)
	}
	found := false
	for _, e := range a.audit.(*memAudit).events {
		if e.Action == "client.disconnect" && e.Target == "robot.example.com/7" {
			found = true
		}
	}
	if !found {
		t.Fatal("disconnect not audited with the client ID")
	}
}

// A client that is not connected to this server is a 404, and nothing is closed.
func TestDisconnectUnlistedClientIs404(t *testing.T) {
	a, fc := clientsAdmin(t)
	if rec := request(a, http.MethodPost, "/domains/robot.example.com/clients/99/disconnect", "", authed()); rec.Code != http.StatusNotFound {
		t.Fatalf("unlisted client: %d, want 404", rec.Code)
	}
	if len(fc.kicked) != 0 {
		t.Fatalf("closed %v for an unlisted client", fc.kicked)
	}
}

func TestDisconnectNeedsANumericID(t *testing.T) {
	a, _ := clientsAdmin(t)
	if rec := request(a, http.MethodPost, "/domains/robot.example.com/clients/abc/disconnect", "", authed()); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-numeric ID: %d, want 400", rec.Code)
	}
}

// Without a session the disconnect is refused.
func TestDisconnectNeedsASession(t *testing.T) {
	a, fc := clientsAdmin(t)
	req := httptest.NewRequest(http.MethodPost, "/domains/robot.example.com/clients/7/disconnect", nil)
	rec := httptest.NewRecorder()
	a.engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d, want 401", rec.Code)
	}
	if len(fc.kicked) != 0 {
		t.Fatal("a client was closed without a session")
	}
}
