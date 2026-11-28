package auth

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Client keys and visitor secrets are encrypted in the database, but read back in clear.
func TestKeysAndSecretsAreEncryptedAtRest(t *testing.T) {
	conn, a := openTestDB(t)
	const apiKey = "client-key-0123456789abcdef-plaintext"
	const secret = "visitor-secret-0123456789abcdef-plaintext"
	if err := a.AddDomain(&Domain{Name: "robot.example.com", ApiKey: apiKey, AllowMultipleConnections: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AddVisitorUser("robot.example.com", "jtorres", secret); err != nil {
		t.Fatal(err)
	}

	var d db.Domain
	conn.First(&d)
	var u db.VisitorUser
	conn.First(&u)
	if !strings.HasPrefix(d.ApiKey, "enc:v1:") || strings.Contains(d.ApiKey, apiKey) {
		t.Fatalf("client key stored in clear: %q", d.ApiKey)
	}
	if !strings.HasPrefix(u.Secret, "enc:v1:") || strings.Contains(u.Secret, secret) {
		t.Fatalf("visitor secret stored in clear: %q", u.Secret)
	}

	got, err := a.GetDomain("robot.example.com")
	if err != nil || got.ApiKey != apiKey {
		t.Fatalf("client key not read back: %v", err)
	}
	if stored, err := a.VisitorUserSecret("robot.example.com", "jtorres"); err != nil || stored != secret {
		t.Fatalf("visitor secret not read back: %v", err)
	}
}

// A rotated secret and an updated key are stored encrypted too.
func TestRotationAndUpdateStayEncrypted(t *testing.T) {
	conn, a := openTestDB(t)
	a.AddDomain(&Domain{Name: "robot.example.com", ApiKey: "old-client-key-0123456789abcdef", AllowMultipleConnections: true})
	a.AddVisitorUser("robot.example.com", "jtorres", "")
	newSecret, err := a.RotateVisitorUser("robot.example.com", "jtorres")
	if err != nil {
		t.Fatal(err)
	}
	d, _ := a.GetDomain("robot.example.com")
	d.ApiKey = "new-client-key-0123456789abcdef"
	if err := a.UpdateDomain(d); err != nil {
		t.Fatal(err)
	}

	var stored db.VisitorUser
	conn.First(&stored)
	var storedDomain db.Domain
	conn.First(&storedDomain)
	if strings.Contains(stored.Secret, newSecret) || strings.Contains(storedDomain.ApiKey, "new-client-key") {
		t.Fatal("rotated secret or updated key stored in clear")
	}
	if got, _ := a.GetDomain("robot.example.com"); got.ApiKey != "new-client-key-0123456789abcdef" {
		t.Fatalf("updated key not read back: %q", got.ApiKey)
	}
}

// The migration encrypts what was stored in clear, leaves encrypted values alone, and a second
// run changes nothing.
func TestMigrationEncryptsClearTextOnce(t *testing.T) {
	conn, a := openTestDB(t)
	// Rows as they were before encryption: written straight to the database.
	conn.Create(&db.Domain{Name: "legacy.example.com", ApiKey: "legacy-client-key-0123456789abcdef", AllowMultipleConnections: true})
	conn.Create(&db.Domain{Name: "empty.example.com", ApiKey: "", AllowMultipleConnections: true})
	var legacy db.Domain
	conn.Where("name = ?", "legacy.example.com").First(&legacy)
	conn.Create(&db.VisitorUser{DomainID: legacy.ID, Username: "old", Secret: "legacy-visitor-secret-0123456789ab"})

	n, err := EncryptStoredSecrets(conn)
	if err != nil || n != 2 {
		t.Fatalf("first run: encrypted %d, err %v; want 2", n, err)
	}
	if got, _ := a.GetDomain("legacy.example.com"); got.ApiKey != "legacy-client-key-0123456789abcdef" {
		t.Fatalf("legacy key unreadable after migration: %q", got.ApiKey)
	}
	if s, err := a.VisitorUserSecret("legacy.example.com", "old"); err != nil || s != "legacy-visitor-secret-0123456789ab" {
		t.Fatalf("legacy secret unreadable after migration: %v", err)
	}

	n, err = EncryptStoredSecrets(conn)
	if err != nil || n != 0 {
		t.Fatalf("second run: encrypted %d, err %v; want 0", n, err)
	}
}

func openTestDB(t *testing.T) (*gorm.DB, AuthManager) {
	t.Helper()
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "secrets.db")), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.AutoMigrate(&db.Domain{}, &db.VisitorUser{}, &db.VisitorToken{}); err != nil {
		t.Fatal(err)
	}
	return conn, NewAuthManagerWithDB(conn)
}
