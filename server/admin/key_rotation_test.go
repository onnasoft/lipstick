package admin

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
)

// rotateAuth keeps one stored domain record, so a PATCH can be read back.
type rotateAuth struct {
	fakeAuth
	rec *auth.Domain
}

func (f *rotateAuth) GetDomain(name string) (*auth.Domain, error) {
	if f.rec == nil || f.rec.Name != name {
		return nil, auth.ErrDomainNotFound
	}
	cp := *f.rec
	return &cp, nil
}
func (f *rotateAuth) UpdateDomain(d *auth.Domain) error {
	cp := *d
	f.rec = &cp
	return nil
}

func rotateAdmin(oldKey string) (*Admin, *rotateAuth) {
	f := &rotateAuth{rec: &auth.Domain{ID: 1, Name: "robot.example.com", ApiKey: oldKey}}
	a := &Admin{authManager: f, store: fakeSessions{valid: testKey}}
	a.SetAudit(newMemAudit())
	configureRouter(a)
	return a, f
}

// Rotating the key stores the new one, drops the connected client, and never records the key.
func TestRotateKeyStoresNewKeyDropsClientAndIsNotAudited(t *testing.T) {
	oldKey := strings.Repeat("a", 64)
	newKey := strings.Repeat("b", 43) // what the panel's Generate button makes: 256 bits, base64url
	a, f := rotateAdmin(oldKey)

	var dropped []string
	a.SetDomainChangedHook(func(domain string) { dropped = append(dropped, domain) })

	rec := request(a, http.MethodPatch, "/domains/robot.example.com", `{"apiKey":"`+newKey+`"}`, authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate: %d %s", rec.Code, rec.Body.String())
	}
	if f.rec.ApiKey != newKey {
		t.Fatalf("new key not stored: %q", f.rec.ApiKey)
	}
	if len(dropped) != 1 || dropped[0] != "robot.example.com" {
		t.Fatalf("connected client not dropped on rotation: %v", dropped)
	}
	if strings.Contains(rec.Body.String(), newKey) {
		t.Fatal("the new key was echoed in the response")
	}
	for _, e := range a.audit.(*memAudit).events {
		if strings.Contains(fmt.Sprintf("%+v", e), newKey) {
			t.Fatal("the new key appeared in the audit record")
		}
	}
}

// A key shorter than 32 characters is refused and the old key stays in place.
func TestRotateKeyRefusesShortKeys(t *testing.T) {
	oldKey := strings.Repeat("a", 64)
	for _, short := range []string{strings.Repeat("c", 16), strings.Repeat("c", 31)} {
		a, f := rotateAdmin(oldKey)
		rec := request(a, http.MethodPatch, "/domains/robot.example.com", `{"apiKey":"`+short+`"}`, authed())
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("key of %d characters: %d, want 400", len(short), rec.Code)
		}
		if f.rec.ApiKey != oldKey {
			t.Fatalf("key of %d characters replaced the old key", len(short))
		}
	}
}
