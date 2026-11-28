package admin

import (
	"net/http"
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
)

// deleteAuth records which domain ID was deleted.
type deleteAuth struct {
	lifecycleAuth
	deletedID uint
	deleted   bool
}

func (f *deleteAuth) DelDomain(id uint) error {
	f.deleted = true
	f.deletedID = id
	return nil
}

// DELETE removes the domain, tells the server to drop its clients, and is audited.
func TestDeleteDomainRemovesItAndDisconnectsClient(t *testing.T) {
	f := &deleteAuth{lifecycleAuth: lifecycleAuth{fakeAuth: fakeAuth{}, existing: map[string]bool{"robot.example.com": true}}}
	a := &Admin{authManager: f, store: fakeSessions{valid: testKey}}
	a.SetAudit(newMemAudit())
	configureRouter(a)

	var changed []string
	a.SetDomainChangedHook(func(domain string) { changed = append(changed, domain) })

	rec := request(a, http.MethodDelete, "/domains/robot.example.com", "", authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if !f.deleted || f.deletedID != 1 {
		t.Fatalf("domain not removed from the store: deleted=%v id=%d", f.deleted, f.deletedID)
	}
	if len(changed) != 1 || changed[0] != "robot.example.com" {
		t.Fatalf("clients not dropped for the deleted domain: %v", changed)
	}
	found := false
	for _, e := range a.audit.(*memAudit).events {
		if e.Action == "domain.delete" && e.Target == "robot.example.com" {
			found = true
		}
	}
	if !found {
		t.Fatal("delete not audited")
	}
}

// Deleting an unknown domain is a 404, and nothing is removed or dropped.
func TestDeleteUnknownDomainIs404(t *testing.T) {
	f := &deleteAuth{lifecycleAuth: lifecycleAuth{fakeAuth: fakeAuth{}, existing: map[string]bool{}}}
	a := &Admin{authManager: f, store: fakeSessions{valid: testKey}}
	a.SetAudit(newMemAudit())
	configureRouter(a)

	dropped := false
	a.SetDomainChangedHook(func(string) { dropped = true })

	rec := request(a, http.MethodDelete, "/domains/nope.example.com", "", authed())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown delete: %d, want 404", rec.Code)
	}
	if f.deleted || dropped {
		t.Fatal("an unknown domain was removed or its clients dropped")
	}
}

var _ auth.AuthManager = (*deleteAuth)(nil)
