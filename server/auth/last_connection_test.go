package auth

import (
	"testing"
	"time"
)

// The last connection of a domain is stored with its time and address, and read back.
func TestRecordClientConnectionIsStored(t *testing.T) {
	a := newTestAuth(t)
	at := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	if err := a.RecordClientConnection("robot.example.com", "203.0.113.7", at); err != nil {
		t.Fatal(err)
	}
	d, err := a.GetDomain("robot.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if d.LastConnectedAt == nil || !d.LastConnectedAt.Equal(at) || d.LastClientIP != "203.0.113.7" {
		t.Fatalf("last connection not read back: %v %q", d.LastConnectedAt, d.LastClientIP)
	}
}

// A domain nobody has connected to has no last connection yet.
func TestNoLastConnectionBeforeTheFirst(t *testing.T) {
	a := newTestAuth(t)
	d, err := a.GetDomain("robot.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if d.LastConnectedAt != nil || d.LastClientIP != "" {
		t.Fatalf("domain has a last connection before any: %v %q", d.LastConnectedAt, d.LastClientIP)
	}
}

// Recording for an unknown domain is refused.
func TestRecordClientConnectionUnknownDomain(t *testing.T) {
	a := newTestAuth(t)
	if err := a.RecordClientConnection("nobody.example.com", "203.0.113.7", time.Now()); err != ErrDomainNotFound {
		t.Fatalf("unknown domain: %v, want ErrDomainNotFound", err)
	}
}
