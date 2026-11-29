package auth

import (
	"strings"
	"testing"
	"time"
)

// codeAt returns the authenticator code for a secret at the time step the given time falls in.
func codeAt(t *testing.T, secret string, at time.Time, offset int64) string {
	t.Helper()
	key, err := b32.DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	return totpAt(key, at.Unix()/30+offset)
}

// RFC 6238, appendix B: the SHA-1 test vector for T=59 is 94287082; with 6 digits it is 287082.
func TestTOTPMatchesRFC6238Vector(t *testing.T) {
	key := []byte("12345678901234567890")
	if got := totpAt(key, 59/30); got != "287082" {
		t.Fatalf("code at T=59: %s, want 287082", got)
	}
}

func setupConfirmed(t *testing.T, store *AdminStore, username string) (secret string, codes []string) {
	t.Helper()
	if err := store.CreateAdminUser(username, strongPassword, RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	secret, uri, err := store.BeginTwoFactorSetup(username)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(uri, "otpauth://totp/Lipstick:"+username+"?secret="+secret) {
		t.Fatalf("otpauth address: %s", uri)
	}
	codes, err = store.ConfirmTwoFactor(username, codeAt(t, secret, time.Now(), 0))
	if err != nil {
		t.Fatal(err)
	}
	return secret, codes
}

func TestConfirmActivatesAndGivesRecoveryCodes(t *testing.T) {
	store, _ := newTestAdminStore(t)
	if err := store.CreateAdminUser("sec", strongPassword, RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	secret, _, err := store.BeginTwoFactorSetup("sec")
	if err != nil {
		t.Fatal(err)
	}
	if active, _ := store.TwoFactorActive("sec"); active {
		t.Fatal("active before the first code was confirmed")
	}
	if _, err := store.ConfirmTwoFactor("sec", "000000"); err != ErrInvalidCode {
		t.Fatalf("wrong code: %v, want ErrInvalidCode", err)
	}
	codes, err := store.ConfirmTwoFactor("sec", codeAt(t, secret, time.Now(), 0))
	if err != nil {
		t.Fatal(err)
	}
	if active, _ := store.TwoFactorActive("sec"); !active {
		t.Fatal("not active after a correct code")
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' || seen[c] {
			t.Fatalf("bad or repeated recovery code %q", c)
		}
		seen[c] = true
	}
	if len(codes) != recoveryCodeCount {
		t.Fatalf("%d recovery codes, want %d", len(codes), recoveryCodeCount)
	}
	if _, _, err := store.BeginTwoFactorSetup("sec"); err != ErrTwoFactorActive {
		t.Fatalf("setup again while active: %v", err)
	}
}

// A code works once: the same step is refused the second time, and the next step is accepted.
func TestAuthenticatorCodeWorksOnce(t *testing.T) {
	store, _ := newTestAdminStore(t)
	secret, _ := setupConfirmed(t, store, "once")
	next := codeAt(t, secret, time.Now(), 1)
	if err := store.VerifyTwoFactor("once", next); err != nil {
		t.Fatalf("next step's code refused: %v", err)
	}
	if err := store.VerifyTwoFactor("once", next); err != ErrInvalidCode {
		t.Fatalf("the same code accepted twice: %v", err)
	}
}

// Codes far from now are refused: the window is one step either side.
func TestAuthenticatorCodeOutsideWindowRefused(t *testing.T) {
	store, _ := newTestAdminStore(t)
	secret, _ := setupConfirmed(t, store, "far")
	if err := store.VerifyTwoFactor("far", codeAt(t, secret, time.Now(), -3)); err != ErrInvalidCode {
		t.Fatalf("a code three steps old was accepted: %v", err)
	}
}

// A recovery code works once, and does not need the authenticator.
func TestRecoveryCodeWorksOnce(t *testing.T) {
	store, _ := newTestAdminStore(t)
	_, codes := setupConfirmed(t, store, "rec")
	if err := store.VerifyTwoFactor("rec", strings.ToLower(codes[0])); err != nil {
		t.Fatalf("recovery code refused (typed in lower case without the dash): %v", err)
	}
	if err := store.VerifyTwoFactor("rec", codes[0]); err != ErrInvalidCode {
		t.Fatalf("recovery code used twice: %v", err)
	}
	if err := store.VerifyTwoFactor("rec", codes[1]); err != nil {
		t.Fatalf("another recovery code refused: %v", err)
	}
}

// Regenerating the codes needs the authenticator: a recovery code cannot make new ones.
func TestRegenerateNeedsTheAuthenticator(t *testing.T) {
	store, _ := newTestAdminStore(t)
	secret, codes := setupConfirmed(t, store, "regen")
	if _, err := store.RegenerateRecoveryCodes("regen", codes[0]); err != ErrInvalidCode {
		t.Fatalf("a recovery code regenerated the codes: %v", err)
	}
	fresh, err := store.RegenerateRecoveryCodes("regen", codeAt(t, secret, time.Now(), 1))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyTwoFactor("regen", codes[2]); err != ErrInvalidCode {
		t.Fatal("an old recovery code still works after regeneration")
	}
	if err := store.VerifyTwoFactor("regen", fresh[0]); err != nil {
		t.Fatalf("a new recovery code refused: %v", err)
	}
}

// Resetting removes the factor and ends every session, so the account must set it up again.
func TestResetRemovesFactorAndEndsSessions(t *testing.T) {
	store, _ := newTestAdminStore(t)
	setupConfirmed(t, store, "lost")
	id, _ := store.Login("lost", strongPassword)
	token, _, err := store.NewSession(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ResetTwoFactor("lost"); err != nil {
		t.Fatal(err)
	}
	if active, _ := store.TwoFactorActive("lost"); active {
		t.Fatal("still active after reset")
	}
	if _, _, err := store.Authenticate(token); err == nil {
		t.Fatal("a session survived the reset")
	}
	if _, _, err := store.BeginTwoFactorSetup("lost"); err != nil {
		t.Fatalf("cannot set up again after reset: %v", err)
	}
}
