package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OnnaSoft/lipstick/server/db"
	"github.com/OnnaSoft/lipstick/server/testservices"
)

// The health check on a real PostgreSQL: up while it answers, and 503 naming the database when it
// does not. The server is the one in testservices/services.yml; the test is skipped without it.
func TestHealthOnRealPostgres(t *testing.T) {
	conn, err := db.NewConnection(testservices.PostgresConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}

	a, _ := lifecycleAdmin()
	a.SetHealthChecks(map[string]func() error{"database": sqlDB.Ping})

	rec := httptest.NewRecorder()
	a.engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"database":"ok"`) {
		t.Fatalf("up database: %d %s", rec.Code, rec.Body.String())
	}

	// The database goes away: the check fails, and the answer names it without the driver's error.
	sqlDB.Close()
	rec = httptest.NewRecorder()
	a.engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, `"database":"down"`) {
		t.Fatalf("closed database: %d %s", rec.Code, body)
	}
	if strings.Contains(body, "connection") || strings.Contains(body, "closed") {
		t.Fatalf("the driver's error leaked into the answer: %s", body)
	}
}
