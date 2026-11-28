package admin

import (
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/auth"
)

// The domain view shows the last connection, and null before the first one.
func TestDomainViewShowsLastConnection(t *testing.T) {
	when := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	seen := toDomainView(&auth.Domain{Name: "robot.example.com", LastConnectedAt: &when, LastClientIP: "203.0.113.7"})
	if seen.LastConnectedAt == nil || !seen.LastConnectedAt.Equal(when) || seen.LastClientIP != "203.0.113.7" {
		t.Fatalf("last connection missing from the view: %+v", seen)
	}
	fresh := toDomainView(&auth.Domain{Name: "new.example.com"})
	if fresh.LastConnectedAt != nil || fresh.LastClientIP != "" {
		t.Fatalf("fresh domain shows a connection: %+v", fresh)
	}
}
