package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/audit"
)

// The server information needs a session, and shows the version the build was given and how long
// the process has been up.
func TestServerInfoNeedsSession(t *testing.T) {
	a := newTestAdmin(testKey)
	if rec := do(a, http.MethodGet, "/server", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d, want 401", rec.Code)
	}
}

func TestServerInfoReportsVersionAndUptime(t *testing.T) {
	a := newTestAdmin(testKey)
	a.SetServerInfo("v9.9.9", time.Now().Add(-90*time.Second))
	rec := do(a, http.MethodGet, "/server", "Bearer "+testKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("server info: %d %s", rec.Code, rec.Body.String())
	}
	var info struct {
		Version       string `json:"version"`
		UptimeSeconds int64  `json:"uptimeSeconds"`
		GoVersion     string `json:"goVersion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Version != "v9.9.9" {
		t.Fatalf("version %q", info.Version)
	}
	if info.UptimeSeconds < 90 || info.UptimeSeconds > 300 {
		t.Fatalf("uptime %d s, want about 90", info.UptimeSeconds)
	}
	if info.GoVersion == "" {
		t.Fatal("no Go version")
	}
}

// A build without a release version says so, rather than an empty string.
func TestServerInfoWithoutVersionSaysDev(t *testing.T) {
	a := newTestAdmin(testKey)
	rec := do(a, http.MethodGet, "/server", "Bearer "+testKey)
	var info struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info.Version != "dev" {
		t.Fatalf("version %q, want dev", info.Version)
	}
}

// Closing all sessions answers ok, ends the cookie, and is audited. A cookie request without the
// CSRF header is refused before anything is closed.
func TestCloseAllMySessions(t *testing.T) {
	a := newTestAdmin(testKey)
	rec := do(a, http.MethodPost, "/account/sessions/revoke-all", "Bearer "+testKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("close all: %d %s", rec.Code, rec.Body.String())
	}
	audited := false
	for _, e := range a.audit.(*memAudit).events {
		if e.Action == "account.sessions_revoke_all" && e.Outcome == audit.OutcomeSucceeded {
			audited = true
		}
	}
	if !audited {
		t.Fatal("closing all sessions was not audited")
	}

	req := httptest.NewRequest(http.MethodPost, "/account/sessions/revoke-all", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: testKey})
	cookieRec := httptest.NewRecorder()
	a.engine.ServeHTTP(cookieRec, req)
	if cookieRec.Code != http.StatusForbidden {
		t.Fatalf("cookie without CSRF header: %d, want 403", cookieRec.Code)
	}
}
