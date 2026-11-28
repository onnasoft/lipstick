package admin

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

type fakeQuota struct {
	used, quota int64
	err         error
}

func (f *fakeQuota) MonthlyUsage(string) (int64, int64, error) { return f.used, f.quota, f.err }

// The quota endpoint shows the month's usage and the quota of the domain.
func TestQuotaEndpointShowsUsageAndQuota(t *testing.T) {
	a, _ := lifecycleAdmin("robot.example.com")
	a.SetQuotaSource(&fakeQuota{used: 300, quota: 1000})
	rec := request(a, http.MethodGet, "/domains/robot.example.com/quota", "", authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("quota: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"usedBytes":300`) || !strings.Contains(body, `"quotaBytes":1000`) || !strings.Contains(body, `"month":"`) {
		t.Fatalf("usage not shown: %s", body)
	}
}

func TestQuotaEndpointUnknownDomainIs404(t *testing.T) {
	a, _ := lifecycleAdmin()
	if rec := request(a, http.MethodGet, "/domains/nope.example.com/quota", "", authed()); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown domain: %d, want 404", rec.Code)
	}
}

// When the usage cannot be read the panel is told so, instead of being shown a 0.
func TestQuotaEndpointSaysWhenUsageIsUnavailable(t *testing.T) {
	a, _ := lifecycleAdmin("robot.example.com")
	a.SetQuotaSource(&fakeQuota{err: errors.New("database down")})
	if rec := request(a, http.MethodGet, "/domains/robot.example.com/quota", "", authed()); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unreadable usage: %d, want 503", rec.Code)
	}
}
