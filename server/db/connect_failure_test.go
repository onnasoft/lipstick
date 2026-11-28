package db

import (
	"testing"

	"github.com/OnnaSoft/lipstick/server/config"
)

// A PostgreSQL that is not there is an error at connection time, not a hang and not a panic. The
// server refuses to start with it. Runs everywhere: port 1 has no server.
func TestPostgresConnectionRefusedIsAnError(t *testing.T) {
	conf := config.DatabaseConfig{Host: "127.0.0.1", Port: 1, User: "lipstick", Password: "x", Database: "lipstick", SSLMode: "disable"}
	if _, err := NewConnection(conf); err == nil {
		t.Fatal("a database that is not there accepted the connection")
	}
}
