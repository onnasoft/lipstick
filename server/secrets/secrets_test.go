package secrets

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func useKey(t *testing.T, fill byte) {
	t.Helper()
	if err := SetKey(bytes.Repeat([]byte{fill}, 32)); err != nil {
		t.Fatal(err)
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	useKey(t, 1)
	sealed, err := Seal("api_key", "a-secret-value-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if !IsSealed(sealed) || strings.Contains(sealed, "a-secret-value") {
		t.Fatalf("value not sealed: %q", sealed)
	}
	clear, err := Open("api_key", sealed)
	if err != nil || clear != "a-secret-value-0123456789abcdef" {
		t.Fatalf("round trip: %q, %v", clear, err)
	}
}

// Two seals of the same value differ, because each uses a fresh nonce.
func TestSealIsRandomised(t *testing.T) {
	useKey(t, 1)
	a, _ := Seal("api_key", "same")
	b, _ := Seal("api_key", "same")
	if a == b {
		t.Fatal("identical ciphertexts for the same value")
	}
}

// A value copied into another column does not decrypt: the label is part of the seal.
func TestValueBoundToItsColumn(t *testing.T) {
	useKey(t, 1)
	sealed, _ := Seal("api_key", "value")
	if _, err := Open("visitor_secret", sealed); err == nil {
		t.Fatal("value opened under another column's label")
	}
}

func TestTamperedValueIsRefused(t *testing.T) {
	useKey(t, 1)
	sealed, _ := Seal("api_key", "value")
	flipped := []byte(sealed)
	flipped[len(flipped)-3] ^= 1
	if _, err := Open("api_key", string(flipped)); err == nil {
		t.Fatal("tampered value accepted")
	}
}

func TestWrongKeyIsRefused(t *testing.T) {
	useKey(t, 1)
	sealed, _ := Seal("api_key", "value")
	useKey(t, 2)
	if _, err := Open("api_key", sealed); err == nil {
		t.Fatal("value opened with another key")
	}
}

// Clear text stored before encryption is returned as it is, so existing rows keep working
// until the migration encrypts them.
func TestClearTextIsReadAsItIs(t *testing.T) {
	useKey(t, 1)
	clear, err := Open("api_key", "legacy-plain-value")
	if err != nil || clear != "legacy-plain-value" {
		t.Fatalf("legacy value: %q, %v", clear, err)
	}
}

func TestSealNeedsAKey(t *testing.T) {
	mu.Lock()
	aead = nil
	mu.Unlock()
	if _, err := Seal("api_key", "value"); err != ErrNotLoaded {
		t.Fatalf("seal without key: %v", err)
	}
	if _, err := Open("api_key", Prefix+"AAAA"); err != ErrNotLoaded {
		t.Fatalf("open without key: %v", err)
	}
}

// Load never creates a key: a missing file is ErrKeyMissing, and nothing is written.
func TestLoadNeverCreatesAKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	if err := Load(path); err != ErrKeyMissing {
		t.Fatalf("missing file: %v, want ErrKeyMissing", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("Load wrote a key file")
	}
}

// Create writes a new key with private permissions, and never replaces an existing one.
func TestCreateWritesPrivateKeyAndRefusesOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	if err := Create(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v, want 0600", info.Mode().Perm())
	}
	sealed, _ := Seal("api_key", "value")

	if err := Create(path); err == nil {
		t.Fatal("existing key file overwritten")
	}
	if err := Load(path); err != nil {
		t.Fatal(err)
	}
	if clear, err := Open("api_key", sealed); err != nil || clear != "value" {
		t.Fatalf("reload with the same file: %q, %v", clear, err)
	}
}

func TestLoadRefusesBadKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	os.WriteFile(path, []byte("not hex"), 0o600)
	if err := Load(path); err == nil {
		t.Fatal("bad key file accepted")
	}
}

// A clear value that looks like a sealed one is refused, so it is never mistaken for one.
func TestSealRefusesTheReservedPrefix(t *testing.T) {
	useKey(t, 1)
	if _, err := Seal("visitor_secret", Prefix+"whatever"); err != ErrReservedPrefix {
		t.Fatalf("reserved prefix: %v", err)
	}
}
