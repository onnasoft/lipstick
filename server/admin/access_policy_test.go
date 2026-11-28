package admin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
)

// policyAuth stores one domain and reports a fixed number of visitor credentials.
type policyAuth struct {
	rotateAuth
	credentials int
}

func (f *policyAuth) CountVisitorCredentials(string) (int, error) { return f.credentials, nil }

func policyAdmin(credentials int, passthrough bool) (*Admin, *policyAuth) {
	f := &policyAuth{
		rotateAuth:  rotateAuth{rec: &auth.Domain{ID: 1, Name: "robot.example.com", ApiKey: strings.Repeat("a", 64), Passthrough: passthrough}},
		credentials: credentials,
	}
	a := &Admin{authManager: f, store: fakeSessions{valid: testKey}}
	a.SetAudit(newMemAudit())
	configureRouter(a)
	return a, f
}

// The admin can require visitor credentials when the domain has a visitor user or token.
func TestAdminRequiresVisitorCredentials(t *testing.T) {
	a, f := policyAdmin(2, false)
	rec := request(a, http.MethodPatch, "/domains/robot.example.com", `{"authLatched":true}`, authed())
	if rec.Code != http.StatusOK {
		t.Fatalf("require credentials: %d %s", rec.Code, rec.Body.String())
	}
	if !f.rec.AuthLatched {
		t.Fatal("restriction not stored")
	}
}

// Without any visitor user or token the restriction would lock every visitor out, so it is refused.
func TestAdminCannotRequireCredentialsWithoutAnyVisitor(t *testing.T) {
	a, f := policyAdmin(0, false)
	rec := request(a, http.MethodPatch, "/domains/robot.example.com", `{"authLatched":true}`, authed())
	if rec.Code != http.StatusConflict {
		t.Fatalf("no visitors: %d, want 409", rec.Code)
	}
	if f.rec.AuthLatched {
		t.Fatal("restriction stored although refused")
	}
}

// Passthrough cannot be combined with the restriction, in either order of the same request.
func TestAdminRequireCredentialsRefusesPassthrough(t *testing.T) {
	a, f := policyAdmin(2, true)
	rec := request(a, http.MethodPatch, "/domains/robot.example.com", `{"authLatched":true}`, authed())
	if rec.Code != http.StatusConflict {
		t.Fatalf("passthrough domain: %d, want 409", rec.Code)
	}
	if f.rec.AuthLatched {
		t.Fatal("restriction stored on a passthrough domain")
	}

	a2, f2 := policyAdmin(2, false)
	rec = request(a2, http.MethodPatch, "/domains/robot.example.com", `{"passthrough":true,"authLatched":true}`, authed())
	if rec.Code != http.StatusConflict {
		t.Fatalf("passthrough in the same request: %d, want 409", rec.Code)
	}
	if f2.rec.AuthLatched || f2.rec.Passthrough {
		t.Fatal("the request was partly applied")
	}
}

// The admin can clear the restriction again, and a value that is not a boolean is a 400.
func TestAdminCanClearAndRejectsNonBoolean(t *testing.T) {
	a, f := policyAdmin(2, false)
	f.rec.AuthLatched = true
	if rec := request(a, http.MethodPatch, "/domains/robot.example.com", `{"authLatched":false}`, authed()); rec.Code != http.StatusOK || f.rec.AuthLatched {
		t.Fatalf("clear: %d latched=%v", rec.Code, f.rec.AuthLatched)
	}
	if rec := request(a, http.MethodPatch, "/domains/robot.example.com", `{"authLatched":"yes"}`, authed()); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-boolean: %d, want 400", rec.Code)
	}
}
