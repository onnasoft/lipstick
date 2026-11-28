package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Revoking a key empties it, drops the connected client, and is audited without the key.
func TestRevokeKeyEmptiesItDropsClientAndIsAudited(t *testing.T) {
	oldKey := strings.Repeat("a", 64)
	a, f := rotateAdmin(oldKey)

	var dropped []string
	a.SetDomainChangedHook(func(domain string) { dropped = append(dropped, domain) })

	rec := request(a, http.MethodPost, "/domains/robot.example.com/key/revoke", "", authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if f.rec.ApiKey != "" {
		t.Fatalf("key still stored after revoke: %q", f.rec.ApiKey)
	}
	if len(dropped) != 1 || dropped[0] != "robot.example.com" {
		t.Fatalf("connected client not dropped on revoke: %v", dropped)
	}
	if strings.Contains(rec.Body.String(), oldKey) {
		t.Fatal("the old key was echoed in the response")
	}
	found := false
	for _, e := range a.audit.(*memAudit).events {
		if e.Action == "domain.key_revoke" && e.Target == "robot.example.com" {
			found = true
		}
		if strings.Contains(e.Target+e.Action, oldKey) {
			t.Fatal("the key appeared in the audit record")
		}
	}
	if !found {
		t.Fatal("revoke not audited")
	}
}

func TestRevokeUnknownDomainIs404(t *testing.T) {
	a, _ := rotateAdmin(strings.Repeat("a", 64))
	if rec := request(a, http.MethodPost, "/domains/nope.example.com/key/revoke", "", authed()); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown domain: %d, want 404", rec.Code)
	}
}

func TestRevokeNeedsASession(t *testing.T) {
	oldKey := strings.Repeat("a", 64)
	a, f := rotateAdmin(oldKey)
	req := httptest.NewRequest(http.MethodPost, "/domains/robot.example.com/key/revoke", nil)
	rec := httptest.NewRecorder()
	a.engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d, want 401", rec.Code)
	}
	if f.rec.ApiKey != oldKey {
		t.Fatal("key revoked without a session")
	}
}
