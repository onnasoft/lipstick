package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A body above the limit is refused before the handler reads it, on public and session routes alike.
func TestOversizedBodyRefusedBeforeReading(t *testing.T) {
	a, _ := lifecycleAdmin()
	big := `{"username":"x","password":"` + strings.Repeat("a", maxAdminBody+1) + `"}`
	for _, path := range []string{"/login", "/web/login", "/domains"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(big))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+testKey)
		rec := httptest.NewRecorder()
		a.engine.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s: oversized body answered %d, want 413", path, rec.Code)
		}
	}
}

// Ordinary requests are not affected by the limit.
func TestNormalBodiesAreUnaffected(t *testing.T) {
	a, _ := lifecycleAdmin()
	rec := request(a, http.MethodPost, "/login", `{"username":"nobody","password":"wrong-password-123"}`, nil)
	if rec.Code == http.StatusRequestEntityTooLarge {
		t.Fatal("a small body refused")
	}
}
