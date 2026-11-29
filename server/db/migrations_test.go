package db

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/OnnaSoft/lipstick/server/config"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "m.db")), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// withBackup replaces the backup for the duration of a test and records its calls.
func withBackup(t *testing.T, fail error) *int {
	t.Helper()
	calls := 0
	old := backupFunc
	backupFunc = func(conf config.DatabaseConfig, dir string, from int) (string, error) {
		calls++
		if fail != nil {
			return "", fail
		}
		return filepath.Join(dir, "copy.dump"), nil
	}
	t.Cleanup(func() { backupFunc = old })
	return &calls
}

// A fresh database gets the whole schema and every migration recorded, with no backup needed.
func TestFreshDatabaseGetsSchemaAndRecords(t *testing.T) {
	conn := openSQLite(t)
	calls := withBackup(t, nil)
	if err := Apply(conn, config.DatabaseConfig{}, migrations); err != nil {
		t.Fatal(err)
	}
	if *calls != 0 {
		t.Fatalf("backup taken for an empty database: %d", *calls)
	}
	if !conn.Migrator().HasTable(&Domain{}) || !conn.Migrator().HasTable(&AuditEvent{}) {
		t.Fatal("schema not created")
	}
	var n int64
	conn.Model(&schemaMigration{}).Count(&n)
	if n != int64(len(migrations)) {
		t.Fatalf("recorded %d migrations, want %d", n, len(migrations))
	}
}

// An existing database is adopted: its tables and rows are kept, it is backed up first, and the
// baseline is recorded without changing anything.
func TestExistingDatabaseIsBackedUpAndAdopted(t *testing.T) {
	conn := openSQLite(t)
	if err := conn.AutoMigrate(&Domain{}, &AdminUser{}); err != nil {
		t.Fatal(err)
	}
	conn.Create(&Domain{Name: "robot.example.com", ApiKey: "key"})
	calls := withBackup(t, nil)
	if err := Apply(conn, config.DatabaseConfig{BackupDir: t.TempDir()}, migrations); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Fatalf("backups taken: %d, want 1", *calls)
	}
	var d Domain
	if err := conn.Where("name = ?", "robot.example.com").First(&d).Error; err != nil {
		t.Fatalf("existing row lost: %v", err)
	}
}

// If the backup fails, no migration runs and nothing is recorded.
func TestBackupFailureStopsEverything(t *testing.T) {
	conn := openSQLite(t)
	if err := conn.AutoMigrate(&Domain{}); err != nil {
		t.Fatal(err)
	}
	withBackup(t, errors.New("pg_dump not found"))
	if err := Apply(conn, config.DatabaseConfig{}, migrations); err == nil {
		t.Fatal("migration ran without a backup")
	}
	var n int64
	conn.Model(&schemaMigration{}).Count(&n)
	if n != 0 {
		t.Fatalf("%d migrations recorded after a failed backup", n)
	}
}

// A second run finds everything recorded: no backup, no change.
func TestSecondRunDoesNothing(t *testing.T) {
	conn := openSQLite(t)
	calls := withBackup(t, nil)
	if err := Apply(conn, config.DatabaseConfig{}, migrations); err != nil {
		t.Fatal(err)
	}
	if err := Apply(conn, config.DatabaseConfig{}, migrations); err != nil {
		t.Fatal(err)
	}
	if *calls != 0 {
		t.Fatalf("second run took a backup: %d", *calls)
	}
}

// A migration that fails is rolled back: its changes are gone and it is not recorded, while the
// ones before it stay applied.
func TestFailingMigrationIsRolledBack(t *testing.T) {
	conn := openSQLite(t)
	list := []migration{
		{1, "creates a table", func(tx *gorm.DB) error { return tx.Exec("CREATE TABLE ok_table (id integer)").Error }},
		{2, "creates then fails", func(tx *gorm.DB) error {
			if err := tx.Exec("CREATE TABLE half_table (id integer)").Error; err != nil {
				return err
			}
			return errors.New("boom")
		}},
	}
	if err := Apply(conn, config.DatabaseConfig{}, list); err == nil {
		t.Fatal("failing migration reported as success")
	}
	if !conn.Migrator().HasTable("ok_table") {
		t.Fatal("migration 1 not kept")
	}
	if conn.Migrator().HasTable("half_table") {
		t.Fatal("migration 2 not rolled back")
	}
	var versions []int
	conn.Model(&schemaMigration{}).Order("version").Pluck("version", &versions)
	if len(versions) != 1 || versions[0] != 1 {
		t.Fatalf("recorded versions %v, want [1]", versions)
	}
}

// The password_hash column is dropped once; a database without it is left alone.
func TestDropsVisitorPasswordHashOnce(t *testing.T) {
	conn := openSQLite(t)
	// A database as the server left it: every table of the models is there.
	if err := conn.AutoMigrate(&Domain{}, &DailyConsumption{}, &RequestLogEntry{}, &VisitorUser{}, &VisitorToken{}, &AdminUser{}, &AdminSession{}, &NodeStatus{}, &AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec("ALTER TABLE visitor_users ADD COLUMN password_hash text").Error; err != nil {
		t.Fatal(err)
	}
	withBackup(t, nil)
	if err := Apply(conn, config.DatabaseConfig{}, migrations); err != nil {
		t.Fatal(err)
	}
	present, err := columnExists(conn, &VisitorUser{}, "password_hash")
	if err != nil || present {
		t.Fatalf("password_hash still there: %v", err)
	}
}

// The admin role is renamed from admin to superuser.
func TestRenamesAdminRole(t *testing.T) {
	conn := openSQLite(t)
	if err := conn.AutoMigrate(&Domain{}, &AdminUser{}); err != nil {
		t.Fatal(err)
	}
	conn.Create(&AdminUser{Username: "old", PasswordHash: "x", Role: "admin"})
	withBackup(t, nil)
	if err := Apply(conn, config.DatabaseConfig{}, migrations); err != nil {
		t.Fatal(err)
	}
	var u AdminUser
	conn.Where("username = ?", "old").First(&u)
	if u.Role != "superuser" {
		t.Fatalf("role %q, want superuser", u.Role)
	}
}

// A database from before the last-use column gets it from migration 4, and running it again
// changes nothing.
func TestAdminSessionsGainLastUseOnce(t *testing.T) {
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "s.db")), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	// The table as it was before migration 4: no last_used_at.
	if err := conn.Exec("CREATE TABLE admin_sessions (id integer PRIMARY KEY, user_id integer, token_hash text, expires_at datetime, revoked_at datetime, created_at datetime)").Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Transaction(func(tx *gorm.DB) error { return sessionLastUse(tx) }); err != nil {
		t.Fatal(err)
	}
	if err := conn.Transaction(func(tx *gorm.DB) error { return sessionLastUse(tx) }); err != nil {
		t.Fatalf("second run: %v", err)
	}
	present, err := columnExists(conn, &AdminSession{}, "last_used_at")
	if err != nil || !present {
		t.Fatalf("column present=%v err=%v", present, err)
	}
}
