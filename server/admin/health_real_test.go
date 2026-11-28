package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// The health check on a real PostgreSQL: up while it answers, and 503 naming the database when it
// does not. Skipped unless LIPSTICK_TEST_PG_HOST is set (see manager/real_services_test.go).
func TestHealthOnRealPostgres(t *testing.T) {
	host := os.Getenv("LIPSTICK_TEST_PG_HOST")
	if host == "" {
		t.Skip("LIPSTICK_TEST_PG_HOST not set")
	}
	port, _ := strconv.Atoi(os.Getenv("LIPSTICK_TEST_PG_PORT"))
	dsn := fmt.Sprintf("host=%s port=%d user=%s dbname=%s sslmode=%s password=%s",
		host, port, os.Getenv("LIPSTICK_TEST_PG_USER"), os.Getenv("LIPSTICK_TEST_PG_DATABASE"),
		os.Getenv("LIPSTICK_TEST_PG_SSLMODE"), os.Getenv("LIPSTICK_TEST_PG_PASSWORD"))
	conn, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}

	a, _ := lifecycleAdmin()
	a.SetHealthChecks(map[string]func() error{"database": sqlDB.Ping})

	rec := httptest.NewRecorder()
	a.engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"database":"ok"`) {
		t.Fatalf("up database: %d %s", rec.Code, rec.Body.String())
	}

	// The database goes away: the check fails, and the answer names it without the driver's error.
	sqlDB.Close()
	rec = httptest.NewRecorder()
	a.engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, `"database":"down"`) {
		t.Fatalf("closed database: %d %s", rec.Code, body)
	}
	if strings.Contains(body, "connection") || strings.Contains(body, "closed") {
		t.Fatalf("the driver's error leaked into the answer: %s", body)
	}
}
