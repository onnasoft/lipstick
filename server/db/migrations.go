package db

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/OnnaSoft/lipstick/server/config"
	"gorm.io/gorm"
)

// migration is one schema or data change. Migrations run in version order, each in its own
// transaction. A migration is reviewed once and then never edited: a change to the schema is a
// new migration, so every database that has run a version runs the same thing.
type migration struct {
	version int
	name    string
	up      func(tx *gorm.DB) error
}

// migrations lists every change to the schema, in order.
//
// Version 1 adopts the schema the server already had. On an empty database it creates the
// tables from the models; on a database that already has them it changes nothing. Version 2 and
// later are explicit: they state the change, and they run once.
var migrations = []migration{
	{1, "baseline: adopt the existing schema", baselineUp},
	{2, "admin role admin becomes superuser", renameAdminRole},
	{3, "visitor users lose password_hash", dropVisitorPasswordHash},
	{4, "admin sessions record when they were last used", sessionLastUse},
	{5, "wrong-password counts are kept in the database, shared by every server", loginFailuresTable},
	{6, "tunnel clients are published by every server, for the cluster view", nodeClientsTable},
	{7, "one traffic row per domain and day, shared by every server", dailyConsumptionUnique},
	{8, "accepted signed visitor requests are kept in the database, shared by every server", visitorNoncesTable},
	{9, "two-factor authentication for superusers: secrets, recovery codes, invitations, session scope", twoFactorSchema},
	{10, "the short form of each client key, shown by the panel", keyHintColumn},
}

// keyHintColumn adds the column that keeps the short form of a client key. AutoMigrate only adds
// what is missing, so it is safe to run again.
func keyHintColumn(tx *gorm.DB) error {
	return tx.AutoMigrate(&Domain{})
}

// backupFunc takes a copy of the database before schema changes are applied to a database that
// already holds data. It returns the path of the copy. Tests replace it.
var backupFunc = pgBackup

// advisoryLockKey serialises migrations across the servers that share one database.
const advisoryLockKey = 7403

// schemaMigration is one row of the record of applied migrations.
type schemaMigration struct {
	Version   int       `gorm:"primary_key"`
	Name      string    `gorm:"not null"`
	AppliedAt time.Time `gorm:"not null"`
}

// Migrate brings the database up to date with the migrations. It exits the process when a
// migration cannot be applied, so the server never runs against a schema it does not know.
func Migrate(conf config.DatabaseConfig) {
	connection, err := GetConnection(conf)
	if err != nil {
		log.Fatal(err)
	}
	if err := Apply(connection, conf, migrations); err != nil {
		log.Fatalf("database migrations: %v", err)
	}
}

// Apply runs the migrations that are not yet recorded in the database, in version order. Before
// the first pending one it backs up a database that already holds data; if the backup fails,
// nothing is changed.
func Apply(conn *gorm.DB, conf config.DatabaseConfig, list []migration) error {
	if err := conn.AutoMigrate(&schemaMigration{}); err != nil {
		return fmt.Errorf("cannot create the migration record: %w", err)
	}
	var applied []schemaMigration
	if err := conn.Order("version").Find(&applied).Error; err != nil {
		return fmt.Errorf("cannot read the migration record: %w", err)
	}
	done := make(map[int]bool, len(applied))
	for _, a := range applied {
		done[a.Version] = true
	}
	var pending []migration
	for _, m := range list {
		if !done[m.version] {
			pending = append(pending, m)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	// A database with our tables holds data: copy it before changing it.
	if conn.Migrator().HasTable(&Domain{}) {
		dir := conf.BackupDir
		if dir == "" {
			dir = "backups"
		}
		path, err := backupFunc(conf, dir, pending[0].version)
		if err != nil {
			return fmt.Errorf("backup before migrating failed, nothing was changed: %w", err)
		}
		log.Printf("database backup written to %s before migration %d", path, pending[0].version)
	}

	for _, m := range pending {
		err := conn.Transaction(func(tx *gorm.DB) error {
			// Serialise with other servers, then check again: another server may have applied it.
			if tx.Dialector.Name() == "postgres" {
				if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", advisoryLockKey).Error; err != nil {
					return err
				}
			}
			var n int64
			if err := tx.Model(&schemaMigration{}).Where("version = ?", m.version).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return nil
			}
			if err := m.up(tx); err != nil {
				return err
			}
			return tx.Create(&schemaMigration{Version: m.version, Name: m.name, AppliedAt: time.Now()}).Error
		})
		if err != nil {
			return fmt.Errorf("migration %d (%s) failed and was rolled back: %w", m.version, m.name, err)
		}
		log.Printf("migration %d applied: %s", m.version, m.name)
	}
	return nil
}

// baselineUp creates the schema on an empty database. A database that already has the tables is
// adopted as it is: nothing is changed, so existing data is never touched.
func baselineUp(tx *gorm.DB) error {
	if tx.Migrator().HasTable(&Domain{}) {
		return nil
	}
	return tx.AutoMigrate(&Domain{}, &DailyConsumption{}, &RequestLogEntry{}, &VisitorUser{}, &VisitorToken{}, &AdminUser{}, &AdminSession{}, &NodeStatus{}, &AuditEvent{})
}

// renameAdminRole changes the first role name, "admin", to "superuser". Idempotent.
func renameAdminRole(tx *gorm.DB) error {
	return tx.Model(&AdminUser{}).Where("role = ?", "admin").Update("role", "superuser").Error
}

// dropVisitorPasswordHash removes the column of the old password scheme. Visitor users created
// before the HMAC scheme have no secret and must be created again. Idempotent.
func dropVisitorPasswordHash(tx *gorm.DB) error {
	// HasColumn looks only at the model's fields, and this column is no longer one of them, so
	// the table's real columns are read instead.
	if !tx.Migrator().HasTable(&VisitorUser{}) {
		return nil
	}
	present, err := columnExists(tx, &VisitorUser{}, "password_hash")
	if err != nil {
		return err
	}
	if !present {
		return nil
	}
	// DropColumn works from the model's fields and would do nothing for this column, so the
	// statement is written out. Both PostgreSQL and SQLite accept it.
	return tx.Exec("ALTER TABLE visitor_users DROP COLUMN password_hash").Error
}

// columnExists reports whether the table of model has a column with that name in the database.
func columnExists(tx *gorm.DB, model interface{}, column string) (bool, error) {
	types, err := tx.Migrator().ColumnTypes(model)
	if err != nil {
		return false, err
	}
	for _, ct := range types {
		if ct.Name() == column {
			return true, nil
		}
	}
	return false, nil
}

// pgBackup writes a copy of the database in pg_dump's custom format, and returns its path. It
// fails when pg_dump fails or the copy is empty.
func pgBackup(conf config.DatabaseConfig, dir string, fromVersion int) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("lipstick-%s-before-v%d.dump", time.Now().Format("20060102-150405"), fromVersion)
	path := filepath.Join(dir, name)
	port := conf.Port
	if port == 0 {
		port = 5432
	}
	cmd := exec.Command("pg_dump", "-Fc", "-h", conf.Host, "-p", strconv.Itoa(port), "-U", conf.User, "-f", path, conf.Database)
	// pg_dump takes its password only from its environment (or a password file), so the
	// child process gets exactly these two settings and no inherited environment.
	cmd.Env = []string{"PGPASSWORD=" + conf.Password, "PGSSLMODE=" + conf.SSLMode}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("pg_dump: %v: %s", err, out)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() == 0 {
		return "", fmt.Errorf("pg_dump wrote an empty file %s", path)
	}
	// The copy holds every table: domains, visitor users, request history and the audit log. It is
	// readable by its owner only, whatever the umask of the process.
	if err := os.Chmod(path, 0o600); err != nil {
		return "", fmt.Errorf("cannot restrict the backup %s: %w", path, err)
	}
	return path, nil
}

// sessionLastUse adds the time of last use to the admin sessions, for the idle limit. Idempotent.
func sessionLastUse(tx *gorm.DB) error {
	if !tx.Migrator().HasTable(&AdminSession{}) {
		return nil
	}
	present, err := columnExists(tx, &AdminSession{}, "last_used_at")
	if err != nil {
		return err
	}
	if present {
		return nil
	}
	return tx.Migrator().AddColumn(&AdminSession{}, "LastUsedAt")
}

// loginFailuresTable creates the table of wrong-password counts. Idempotent.
func loginFailuresTable(tx *gorm.DB) error {
	return tx.AutoMigrate(&AdminLoginFailure{})
}

// nodeClientsTable creates the table of connected clients per server. Idempotent.
func nodeClientsTable(tx *gorm.DB) error {
	return tx.AutoMigrate(&NodeClient{})
}

// dailyConsumptionUnique makes a domain and a day one row. Rows that two servers created for the same
// day are merged first: the bytes of each group go to its first row, and the others are removed, so no
// byte is lost. Idempotent.
func dailyConsumptionUnique(tx *gorm.DB) error {
	if !tx.Migrator().HasTable(&DailyConsumption{}) {
		return nil
	}
	if tx.Migrator().HasIndex(&DailyConsumption{}, "idx_daily_domain_date") {
		return nil
	}
	var rows []DailyConsumption
	if err := tx.Order("id").Find(&rows).Error; err != nil {
		return err
	}
	type key struct {
		domain string
		day    string
	}
	first := map[key]int{} // key -> index in rows of the row that is kept
	for i, r := range rows {
		k := key{r.Domain, r.Date.Format("2006-01-02")}
		if j, ok := first[k]; ok {
			rows[j].BytesUsed += r.BytesUsed
			if err := tx.Model(&DailyConsumption{}).Where("id = ?", rows[j].ID).
				Update("bytes_used", rows[j].BytesUsed).Error; err != nil {
				return err
			}
			if err := tx.Delete(&DailyConsumption{}, r.ID).Error; err != nil {
				return err
			}
			continue
		}
		first[k] = i
	}
	return tx.Migrator().CreateIndex(&DailyConsumption{}, "idx_daily_domain_date")
}

// visitorNoncesTable creates the table of accepted signed visitor requests. Idempotent.
func visitorNoncesTable(tx *gorm.DB) error {
	return tx.AutoMigrate(&VisitorNonce{})
}

// twoFactorSchema adds the columns of two-factor authentication and the recovery-code table.
// AutoMigrate only adds what is missing, so it is safe to run again.
func twoFactorSchema(tx *gorm.DB) error {
	return tx.AutoMigrate(&AdminUser{}, &AdminSession{}, &AdminRecoveryCode{})
}
