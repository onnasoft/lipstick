package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/manager"
)

func clusterAdmin(t *testing.T, fn func(string) ([]manager.ClusterClient, error)) *Admin {
	t.Helper()
	a, _ := lifecycleAdmin("robot.example.com")
	a.SetClusterClients(fn, "a:5051")
	return a
}

// The cluster list shows clients of every server, and marks the ones connected to this server.
func TestClusterClientsShowsEveryServerAndMarksLocal(t *testing.T) {
	now := time.Now()
	a := clusterAdmin(t, func(domain string) ([]manager.ClusterClient, error) {
		return []manager.ClusterClient{
			{Node: "a:5051", Domain: domain, ID: 1, IP: "203.0.113.7", Address: "203.0.113.7:51422", ConnectedAt: now},
			{Node: "b:5051", Domain: domain, ID: 4, IP: "198.51.100.4", Address: "198.51.100.4:33000", ConnectedAt: now},
		}, nil
	})
	rec := request(a, http.MethodGet, "/domains/robot.example.com/clients/cluster", "", authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("cluster clients: %d %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Clustered bool `json:"clustered"`
		Clients   []struct {
			Node  string `json:"node"`
			Local bool   `json:"local"`
		} `json:"clients"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Clustered || len(view.Clients) != 2 {
		t.Fatalf("view: %+v", view)
	}
	if !view.Clients[0].Local || view.Clients[1].Local {
		t.Fatalf("local flags wrong: %+v", view.Clients)
	}
}

// Without a cluster the answer says so, and lists nothing.
func TestClusterClientsWithoutClusterSaysSo(t *testing.T) {
	a, _ := lifecycleAdmin("robot.example.com")
	rec := request(a, http.MethodGet, "/domains/robot.example.com/clients/cluster", "", authed())
	if rec.Code != http.StatusOK || rec.Body.String() != `{"clustered":false,"clients":[]}` {
		t.Fatalf("single server: %d %s", rec.Code, rec.Body.String())
	}
}

func TestClusterClientsErrors(t *testing.T) {
	a := clusterAdmin(t, func(string) ([]manager.ClusterClient, error) { return nil, errors.New("db down") })
	if rec := request(a, http.MethodGet, "/domains/robot.example.com/clients/cluster", "", authed()); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("database down: %d, want 503", rec.Code)
	}
	if rec := request(a, http.MethodGet, "/domains/nope.example.com/clients/cluster", "", authed()); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown domain: %d, want 404", rec.Code)
	}
	if rec := request(a, http.MethodGet, "/domains/robot.example.com/clients/cluster", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d, want 401", rec.Code)
	}
}
