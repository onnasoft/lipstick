package auth

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OnnaSoft/lipstick/server/secrets"
)

// restoreTestKey puts back the key the other tests of this package use.
func restoreTestKey(t *testing.T) {
	t.Helper()
	if err := secrets.SetKey(bytes.Repeat([]byte{7}, 32)); err != nil {
		t.Fatal(err)
	}
}

// A cluster server with no key file refuses to start, and does not create one.
func TestClusterRefusesToCreateAKey(t *testing.T) {
	conn, _ := openTestDB(t)
	path := filepath.Join(t.TempDir(), "secret.key")
	if _, err := LoadSecretKey(conn, path, true); err == nil || !strings.Contains(err.Error(), "never created here") {
		t.Fatalf("cluster without key: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a key file was created in a cluster")
	}
}

// On a single server a missing key is created even when the database holds encrypted data. The
// old data cannot be read afterwards, and the server says so in its log.
func TestSingleServerCreatesKeyAndLosesEncryptedData(t *testing.T) {
	defer restoreTestKey(t)
	conn, a := openTestDB(t)
	if err := a.AddDomain(&Domain{Name: "robot.example.com", ApiKey: "client-key-0123456789abcdef", AllowMultipleConnections: true}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "secret.key")
	created, err := LoadSecretKey(conn, path, false)
	if err != nil || !created {
		t.Fatalf("single server with encrypted data: created=%v err=%v", created, err)
	}
	if _, err := a.GetDomain("robot.example.com"); err == nil {
		t.Fatal("old encrypted key still readable with a new key")
	}
}

// An empty database with no key file gets a new key, once.
func TestEmptyDatabaseCreatesTheKey(t *testing.T) {
	defer restoreTestKey(t)
	conn, _ := openTestDB(t)
	path := filepath.Join(t.TempDir(), "secret.key")
	created, err := LoadSecretKey(conn, path, false)
	if err != nil || !created {
		t.Fatalf("empty database: created=%v err=%v", created, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if created, err := LoadSecretKey(conn, path, false); err != nil || created {
		t.Fatalf("second start: created=%v err=%v", created, err)
	}
}

// With a key file present it is loaded and nothing else is checked.
func TestExistingKeyFileIsLoaded(t *testing.T) {
	defer restoreTestKey(t)
	conn, _ := openTestDB(t)
	path := filepath.Join(t.TempDir(), "secret.key")
	os.WriteFile(path, []byte(strings.Repeat("07", 32)+"\n"), 0o600)
	if created, err := LoadSecretKey(conn, path, true); err != nil || created {
		t.Fatalf("existing key in a cluster: created=%v err=%v", created, err)
	}
}
