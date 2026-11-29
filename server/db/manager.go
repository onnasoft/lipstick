package db

import (
	"fmt"
	"log"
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

func NewConnection(conf config.DatabaseConfig) (*gorm.DB, error) {
	dsn := databaseDSN(conf)

	connection, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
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
