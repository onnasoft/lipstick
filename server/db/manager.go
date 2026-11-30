package db

import (
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"

	"github.com/OnnaSoft/lipstick/server/config"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var (
	connMu            sync.Mutex
	defaultConnection *gorm.DB
)

// databaseDSN builds the connection string. Every field matters: the port in particular.
// debugMode is set from the configuration (debug: true) before any connection is opened.
var debugMode bool

// SetDebug sets whether connections are opened in debug mode.
func SetDebug(on bool) { debugMode = on }

func databaseDSN(conf config.DatabaseConfig) string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s dbname=%s sslmode=%s password=%s",
		conf.Host, conf.Port, conf.User, conf.Database, conf.SSLMode, conf.Password,
	)
}

// identifierPattern is what createDatabase accepts as a database name: no quoting is needed, so
// nothing can be injected into the CREATE DATABASE statement.
var identifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

// isMissingDatabase reports whether the server answered that the database does not exist
// (SQLSTATE 3D000).
func isMissingDatabase(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "SQLSTATE 3D000") || strings.Contains(err.Error(), "does not exist"))
}

// createDatabase creates conf.Database through the "postgres" database. A database that another
// server created in the meantime is fine.
func createDatabase(conf config.DatabaseConfig) error {
	if !identifierPattern.MatchString(conf.Database) {
		return fmt.Errorf("database.database %q cannot be created: use letters, digits and underscores, starting with a letter or underscore", conf.Database)
	}
	admin := conf
	admin.Database = "postgres"
	maintenance, err := gorm.Open(postgres.Open(databaseDSN(admin)), &gorm.Config{})
	if err != nil {
		return fmt.Errorf("cannot connect to the postgres database to create %q: %w", conf.Database, err)
	}
	sqlDB, err := maintenance.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	if _, err := sqlDB.Exec(`CREATE DATABASE "` + conf.Database + `"`); err != nil {
		if strings.Contains(err.Error(), "already exists") {
			return nil
		}
		return fmt.Errorf("cannot create database %q (the user needs the CREATEDB permission): %w", conf.Database, err)
	}
	log.Printf("database %q did not exist: created it", conf.Database)
	return nil
}

func NewConnection(conf config.DatabaseConfig) (*gorm.DB, error) {
	dsn := databaseDSN(conf)

	connection, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil && conf.Create && isMissingDatabase(err) {
		if cerr := createDatabase(conf); cerr != nil {
			return nil, fmt.Errorf("failed to connect to database: %w; %v", err, cerr)
		}
		connection, err = gorm.Open(postgres.Open(dsn), &gorm.Config{})
	}
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	if debugMode {
		db, _ := connection.DB()
		db.SetMaxOpenConns(10)
		db.SetMaxIdleConns(5)
		fmt.Println("DEBUG mode: Database logging enabled.")
	}

	return connection, nil
}

// GetConnection returns the shared database handle, opening it on first use.
// It is safe to call from several goroutines.
func GetConnection(conf config.DatabaseConfig) (*gorm.DB, error) {
	connMu.Lock()
	defer connMu.Unlock()

	if defaultConnection == nil {
		connection, err := NewConnection(conf)
		if err != nil {
			return nil, err
		}
		defaultConnection = connection
	}

	return defaultConnection, nil
}

func CloseConnection() {
	if defaultConnection != nil {
		sqlDB, err := defaultConnection.DB()
		if err != nil {
			log.Printf("failed to get native DB connection: %v", err)
		}
		sqlDB.Close()
	}
}
