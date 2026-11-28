package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OnnaSoft/lipstick/server/limits"
)

type fakeLimits struct{ s limits.Settings }

func (f fakeLimits) Limits() limits.Settings { return f.s }

// The server-wide limits are shown as configured, under their panel names.
func TestLimitsEndpointShowsServerWideLimits(t *testing.T) {
	a, _ := lifecycleAdmin()
	a.SetLimitsSource(fakeLimits{s: limits.Settings{ConnsPerIP: 20, ConnsPerDomain: 200, DomainBandwidth: 1 << 20, DomainMonthlyQuota: 5 << 30, VisitorIdleSeconds: 600}})
	rec := request(a, http.MethodGet, "/limits", "", authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("limits: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"connectionsPerIp":20`, `"connectionsPerDomain":200`, `"domainBandwidthBytesPerSecond":1048576`, `"domainMonthlyQuotaBytes":5368709120`, `"visitorIdleSeconds":600`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}
}

// The limits need a session, like the rest of the admin API.
func TestLimitsEndpointNeedsASession(t *testing.T) {
	a, _ := lifecycleAdmin()
	req := httptest.NewRequest(http.MethodGet, "/limits", nil)
	rec := httptest.NewRecorder()
	a.engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d, want 401", rec.Code)
	}
}
