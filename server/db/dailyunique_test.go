package db

import (
	"path/filepath"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// A database from before the unique day rows has two rows for one domain and day. The migration
// merges them into one with the sum of their bytes, and adds the unique index. A second run changes
// nothing.
func TestDuplicateDayRowsAreMergedWithoutLosingBytes(t *testing.T) {
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "d.db")), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	// The table as it was before the unique index: no index on domain and date.
	if err := conn.Exec("CREATE TABLE daily_consumptions (id integer PRIMARY KEY AUTOINCREMENT, domain text NOT NULL, date date NOT NULL, month text NOT NULL, bytes_used integer NOT NULL DEFAULT 0, created_at datetime, updated_at datetime)").Error; err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	for _, bytes := range []int64{100, 250, 50} {
		if err := conn.Exec("INSERT INTO daily_consumptions (domain, date, month, bytes_used) VALUES (?, ?, ?, ?)",
			"robot.example.com", day, "2026-11", bytes).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.Exec("INSERT INTO daily_consumptions (domain, date, month, bytes_used) VALUES (?, ?, ?, ?)",
		"other.example.com", day, "2026-11", 7).Error; err != nil {
		t.Fatal(err)
	}

	if err := conn.Transaction(dailyConsumptionUnique); err != nil {
		t.Fatalf("migration: %v", err)
	}
	var rows []DailyConsumption
	conn.Order("domain").Find(&rows)
	if len(rows) != 2 {
		t.Fatalf("%d rows after the merge, want 2", len(rows))
	}
	if rows[0].Domain != "other.example.com" || rows[0].BytesUsed != 7 {
		t.Fatalf("other domain changed: %+v", rows[0])
	}
	if rows[1].BytesUsed != 400 {
		t.Fatalf("robot bytes %d, want 400 (100+250+50)", rows[1].BytesUsed)
	}
	if err := conn.Exec("INSERT INTO daily_consumptions (domain, date, month, bytes_used) VALUES (?, ?, ?, ?)",
		"robot.example.com", day, "2026-11", 1).Error; err == nil {
		t.Fatal("a second row for the same domain and day was accepted")
	}

	if err := conn.Transaction(dailyConsumptionUnique); err != nil {
		t.Fatalf("second run: %v", err)
	}
}
