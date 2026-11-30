package manager

import (
	"github.com/OnnaSoft/lipstick/helper"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/gin-gonic/gin"
)

// probeUpgrade sends a setup request for host with key, and returns the status and the body.
func probeUpgrade(t *testing.T, r *router, host, key string) (int, string) {
	t.Helper()
	engine := gin.New()
	engine.GET(controlPath, r.upgrade)
	req := httptest.NewRequest(http.MethodGet, "http://"+testTunnelHost+":5050"+controlPath, nil)
	req.Header.Set(helper.DomainHeader, host)
	if key != "" {
		req.Header.Set("Authorization", key)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// The public port must not tell a caller without the key which domains exist or which are
// disabled. An unknown domain, a domain with an empty key, and a wrong key all give the same answer.
func TestSetupAnswersAllKeylessCallersAlike(t *testing.T) {
	r := newTestRouter(map[string]*auth.Domain{
		"app.example.com":   {Name: "app.example.com", ApiKey: "the-real-key-0123456789abcdefghijk"},
		"empty.example.com": {Name: "empty.example.com", ApiKey: ""},
	})
	type answer struct {
		code int
		body string
	}
	unknown := func() answer { c, b := probeUpgrade(t, r, "nope.example.com", "x"); return answer{c, b} }
	wrongKey := func() answer { c, b := probeUpgrade(t, r, "app.example.com", "wrong"); return answer{c, b} }
	noKey := func() answer { c, b := probeUpgrade(t, r, "app.example.com", ""); return answer{c, b} }
	emptyKey := func() answer { c, b := probeUpgrade(t, r, "empty.example.com", "x"); return answer{c, b} }

	want := unknown()
	for name, got := range map[string]answer{"wrong key": wrongKey(), "no key": noKey(), "empty configured key": emptyKey()} {
		if got != want {
			t.Errorf("%s answered %+v, an unknown domain answered %+v: the answers differ", name, got, want)
		}
	}
	if want.code != http.StatusUnauthorized {
		t.Errorf("keyless answer is %d, want 401", want.code)
	}
}

// A disabled domain is revealed only to a caller that proves the key.
func TestDisabledDomainIsRevealedOnlyWithTheKey(t *testing.T) {
	const key = "the-real-key-0123456789abcdefghijk"
	r := newTestRouter(map[string]*auth.Domain{
		"off.example.com": {Name: "off.example.com", ApiKey: key, Disabled: true},
	})
	if code, _ := probeUpgrade(t, r, "off.example.com", "wrong"); code != http.StatusUnauthorized {
		t.Errorf("keyless caller of a disabled domain got %d, want 401", code)
	}
	if code, _ := probeUpgrade(t, r, "off.example.com", key); code != http.StatusForbidden {
		t.Errorf("key holder of a disabled domain got %d, want 403", code)
	}
}
