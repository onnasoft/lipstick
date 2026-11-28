package manager

import (
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
)

// After a revoke the domain has no key: the old key and an empty key are both refused.
func TestRevokedDomainRefusesEveryKey(t *testing.T) {
	const oldKey = "old-key-0123456789abcdef0123456789"
	domains := map[string]*auth.Domain{
		"app.example.com": {Name: "app.example.com", ApiKey: oldKey},
	}
	r := newTestRouter(domains)
	if !passesKeyCheck(t, r, oldKey) {
		t.Fatal("old key refused before revoke")
	}

	// What RevokeKey leaves in the store.
	domains["app.example.com"].ApiKey = ""

	if passesKeyCheck(t, r, oldKey) {
		t.Errorf("old key still accepted after revoke")
	}
	if passesKeyCheck(t, r, "") {
		t.Errorf("empty key accepted after revoke")
	}
}
