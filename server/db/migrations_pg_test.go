package db

import (
	"fmt"
	"os"
	"testing"

	"github.com/OnnaSoft/lipstick/server/config"
	"github.com/OnnaSoft/lipstick/server/testservices"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// pgTestConfig is the PostgreSQL named in testservices/services.yml. The test is skipped when
// there is none. It works in a schema of its own, which it creates and drops, so the database it
// runs in keeps its tables.
func pgTestConfig(t *testing.T) config.DatabaseConfig {
	t.Helper()
	return testservices.PostgresConfig(t)
}

// openSchema opens the database with a schema of its own in the search path, creating it first.
// The returned cleanup drops the schema.
func openSchema(t *testing.T, conf config.DatabaseConfig, name string) (*gorm.DB, func()) {
	t.Helper()
	root, err := gorm.Open(postgres.Open(databaseDSN(conf)), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Exec(fmt.Sprintf("CREATE SCHEMA %s", name)).Error; err != nil {
		t.Fatal(err)
	}
	conn, err := gorm.Open(postgres.Open(databaseDSN(conf)+" search_path="+name), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	return conn, func() {
		sqlDB, _ := conn.DB()
		sqlDB.Close()
		root.Exec(fmt.Sprintf("DROP SCHEMA %s CASCADE", name))
	}
}

// On PostgreSQL: an empty schema gets all migrations with no backup; a schema that holds tables is
// backed up with pg_dump first, adopted, and the record is written once.
func TestPostgresMigrationsAndRealBackup(t *testing.T) {
	conf := pgTestConfig(t)
	conf.BackupDir = t.TempDir()

	fresh, dropFresh := openSchema(t, conf, "lip_mig_fresh")
	defer dropFresh()
	old := backupFunc
	backupFunc = func(config.DatabaseConfig, string, int) (string, error) {
		t.Fatal("backup taken for an empty schema")
		return "", nil
	}
	if err := Apply(fresh, conf, migrations); err != nil {
		t.Fatal(err)
	}
	backupFunc = old
	if !fresh.Migrator().HasTable(&Domain{}) {
		t.Fatal("schema not created on PostgreSQL")
	}

	existing, dropExisting := openSchema(t, conf, "lip_mig_existing")
	defer dropExisting()
	if err := existing.AutoMigrate(&Domain{}, &AdminUser{}); err != nil {
		t.Fatal(err)
	}
	existing.Create(&Domain{Name: "robot.example.com", ApiKey: "key"})
	if err := Apply(existing, conf, migrations); err != nil {
		t.Fatalf("existing schema: %v", err)
	}
	var n int64
	existing.Model(&schemaMigration{}).Count(&n)
	if n != int64(len(migrations)) {
		t.Fatalf("recorded %d migrations, want %d", n, len(migrations))
	}
	var d Domain
	if err := existing.Where("name = ?", "robot.example.com").First(&d).Error; err != nil {
		t.Fatalf("existing row lost: %v", err)
	}
}

// The backup file is readable by its owner only, whatever the process umask.
func TestPostgresBackupFileIsOwnerOnly(t *testing.T) {
	conf := pgTestConfig(t)
	dir := t.TempDir()
	path, err := pgBackup(conf, dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("backup mode %o, want 600", mode)
	}
}
