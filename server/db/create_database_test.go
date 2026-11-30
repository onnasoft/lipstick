package db

import (
	"errors"
	"strings"
	"testing"

	"github.com/OnnaSoft/lipstick/server/config"
)

// A name that is not a plain identifier is refused before any connection is opened.
func TestCreateDatabaseRefusesUnsafeNames(t *testing.T) {
	for _, name := range []string{`bad"name`, "x; DROP DATABASE y", "1starts_with_digit", "", "has-dash"} {
		err := createDatabase(config.DatabaseConfig{Host: "127.0.0.1", Port: 1, Database: name})
		if err == nil || !strings.Contains(err.Error(), "cannot be created") {
			t.Errorf("name %q not refused as unsafe: %v", name, err)
		}
	}
}

func TestIsMissingDatabase(t *testing.T) {
	if !isMissingDatabase(errors.New(`FATAL: database "x" does not exist (SQLSTATE 3D000)`)) {
		t.Error("missing database not recognised")
	}
	if isMissingDatabase(errors.New("connection refused")) {
		t.Error("a connection error was taken for a missing database")
	}
}
