package manager

import (
	"net/http"
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
)

// After a rotation the stored key is the new one: the old key is refused at once, and the
// new key gets past the check (it may then fail for other reasons, but never with 401).
func TestRotatedKeyReplacesTheOldOne(t *testing.T) {
	const oldKey = "old-key-0123456789abcdef0123456789"
	const newKey = "new-key-0123456789abcdef0123456789"
	domains := map[string]*auth.Domain{
		"app.example.com": {Name: "app.example.com", ApiKey: oldKey},
	}
	r := newTestRouter(domains)

	if !passesKeyCheck(t, r, oldKey) {
		t.Fatalf("old key refused before rotation")
	}

	// What UpdateDomain leaves in the store after a PATCH with a new apiKey.
	domains["app.example.com"].ApiKey = newKey

	if passesKeyCheck(t, r, oldKey) {
		t.Errorf("old key still accepted after rotation")
	}
	if !passesKeyCheck(t, r, newKey) {
		t.Errorf("new key refused after rotation")
	}
}

// passesKeyCheck reports whether the key got past the tunnel check. A request that passes
// goes on to hijack the connection, which the test recorder cannot do: that panic means
// the key was accepted, and any 401 means it was refused.
func passesKeyCheck(t *testing.T, r *router, key string) (passed bool) {
	defer func() {
		if recover() != nil {
			passed = true
		}
	}()
	return serveUpgrade(t, r, key) != http.StatusUnauthorized
}
