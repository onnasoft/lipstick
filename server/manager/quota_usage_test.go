package manager

import (
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
)

// The monthly usage reports what the domain used and its own quota.
func TestMonthlyUsageReportsUsageAndOwnQuota(t *testing.T) {
	m, conn := quotaManager(t, auth.Domain{Name: "app.example.com", MonthlyQuotaBytes: 1000}, 500)
	addUsage(t, conn, "app.example.com", 300)
	used, quota, err := m.MonthlyUsage("app.example.com")
	if err != nil || used != 300 || quota != 1000 {
		t.Fatalf("usage %d quota %d err %v; want 300, 1000", used, quota, err)
	}
}

// A domain without a quota of its own reports the server default.
func TestMonthlyUsageUsesServerDefaultQuota(t *testing.T) {
	m, _ := quotaManager(t, auth.Domain{Name: "app.example.com"}, 500)
	_, quota, err := m.MonthlyUsage("app.example.com")
	if err != nil || quota != 500 {
		t.Fatalf("quota %d err %v; want the server default 500", quota, err)
	}
}
