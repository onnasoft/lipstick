package auth

import "testing"

func TestKeyHintShowsTheEdgesOnly(t *testing.T) {
	if got := KeyHint("a1b2c3d4e5f60718293a4b5c6d7e8f90"); got != "a1b2…8f90" {
		t.Fatalf("hint = %q", got)
	}
	if KeyHint("") != "" {
		t.Fatal("no key must have no hint")
	}
	if KeyHint("short") != "…" {
		t.Fatal("a short key must not show characters")
	}
}

// The hint is stored when a key is set, read back with the domain, and cleared with the key.
func TestKeyHintIsStoredWithTheDomain(t *testing.T) {
	a := newTestAuth(t)
	d, err := a.GetDomain("robot.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if d.KeyHint != KeyHint(d.ApiKey) || d.KeyHint == "" {
		t.Fatalf("hint not stored on add: %q for key %q", d.KeyHint, d.ApiKey)
	}

	d.ApiKey = "a1b2c3d4e5f60718293a4b5c6d7e8f90"
	if err := a.UpdateDomain(d); err != nil {
		t.Fatal(err)
	}
	again, _ := a.GetDomain("robot.example.com")
	if again.KeyHint != "a1b2…8f90" {
		t.Fatalf("hint after change = %q", again.KeyHint)
	}

	again.ApiKey = ""
	if err := a.UpdateDomain(again); err != nil {
		t.Fatal(err)
	}
	empty, _ := a.GetDomain("robot.example.com")
	if empty.KeyHint != "" {
		t.Fatalf("hint after revoke = %q, want empty", empty.KeyHint)
	}
}
