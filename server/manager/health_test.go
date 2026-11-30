package manager

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/gin-gonic/gin"
)

func managerEngine(domains map[string]*auth.Domain) *gin.Engine {
	m := &Manager{authManager: &fakeAuth{domains: domains}}
	configureRouter(m)
	return m.engine
}

func get(e *gin.Engine, host, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

// /health is not served on the public port any more: health lives in the admin API. Every host
// gets the same answer for it, so it cannot reveal whether a domain exists.
func TestHealthIsNotServedPublicly(t *testing.T) {
	e := managerEngine(map[string]*auth.Domain{
		"app.example.com": {Name: "app.example.com", ApiKey: "k"},
	})
	var first *httptest.ResponseRecorder
	for _, host := range []string{"app.example.com:5050", "nope.example.com:5050", "connect.example.com:5050"} {
		rec := get(e, host, "/health")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: /health answered %d, want 404", host, rec.Code)
		}
		if first == nil {
			first = rec
		} else if rec.Body.String() != first.Body.String() {
			t.Fatalf("bodies differ between hosts: %q vs %q", first.Body.String(), rec.Body.String())
		}
	}
}

// Traffic statistics moved to the admin API, which requires the admin key.
func TestManagerNoLongerServesTraffic(t *testing.T) {
	e := managerEngine(map[string]*auth.Domain{})
	if rec := get(e, "app.example.com:5051", "/traffic?from=2026-01-01&to=2026-01-31"); rec.Code == http.StatusOK {
		t.Fatalf("/traffic on the manager port must not answer 200, got %d", rec.Code)
	}
}
