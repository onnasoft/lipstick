// Package testservices gives the tests the real PostgreSQL and NATS servers they run against.
//
// The servers are named in services.yml, next to this file. The file is not committed (it can
// hold passwords): copy services.example.yml to services.yml and fill it in. Without the file,
// or without a section in it, the tests that need that server are skipped.
package testservices

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/OnnaSoft/lipstick/server/config"
	"gopkg.in/yaml.v3"
)

// Postgres describes a PostgreSQL server for the tests.
type Postgres struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Database string `yaml:"database"`
	SSLMode  string `yaml:"sslmode"`
	// Container is the Docker container the tests stop and start to simulate an outage.
	// Empty skips those tests.
	Container string `yaml:"container"`
}

// Nats describes a NATS server for the tests.
type Nats struct {
	URL string `yaml:"url"`
	// Container is the Docker container the tests stop and start to simulate an outage.
	// Empty skips those tests.
	Container string `yaml:"container"`
	// AuthURL is a NATS server that requires Token. Empty skips the authentication test.
	AuthURL string `yaml:"auth_url"`
	Token   string `yaml:"token"`
}

type services struct {
	Postgres Postgres `yaml:"postgres"`
	Nats     Nats     `yaml:"nats"`
}

// file is services.yml, beside this source file, wherever the tests are run from.
var file = func() string {
	_, here, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(here), "services.yml")
}()

func load(t testing.TB) services {
	t.Helper()
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		t.Skip("no services.yml: copy testservices/services.example.yml to testservices/services.yml")
	}
	if err != nil {
		t.Fatal(err)
	}
	var s services
	if err := yaml.Unmarshal(data, &s); err != nil {
		t.Fatalf("services.yml: %v", err)
	}
	return s
}

// PostgresServer returns the PostgreSQL section of services.yml. It skips the test when there is
// no host.
func PostgresServer(t testing.TB) Postgres {
	t.Helper()
	p := load(t).Postgres
	if p.Host == "" {
		t.Skip("no postgres section in services.yml")
	}
	return p
}

// PostgresConfig returns the database configuration for the PostgreSQL in services.yml.
func PostgresConfig(t testing.TB) config.DatabaseConfig {
	t.Helper()
	p := PostgresServer(t)
	return config.DatabaseConfig{
		Host: p.Host, Port: p.Port, User: p.User, Password: p.Password,
		Database: p.Database, SSLMode: p.SSLMode,
	}
}

// NatsServer returns the NATS section of services.yml. It skips the test when there is no URL.
func NatsServer(t testing.TB) Nats {
	t.Helper()
	n := load(t).Nats
	if n.URL == "" {
		t.Skip("no nats section in services.yml")
	}
	return n
}

// NatsAuthServer returns the authenticated NATS server of services.yml. It skips the test when
// there is none.
func NatsAuthServer(t testing.TB) Nats {
	t.Helper()
	n := load(t).Nats
	if n.AuthURL == "" || n.Token == "" {
		t.Skip("no nats auth_url and token in services.yml")
	}
	return Nats{URL: n.AuthURL, Token: n.Token}
}
