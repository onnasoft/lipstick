package traffic

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Many writers at once, on several connections, as several servers would: every byte lands, and the
// day is one row.
func TestConcurrentAddsToTheDayAreOneRowAndExact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "acct.db") + "?_busy_timeout=20000"
	conn, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.AutoMigrate(&db.DailyConsumption{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, 200)
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start // all writers start together, so the first day's row is created by many at once
			errs <- addDailyBytes(conn, "robot.example.com", 1000, now)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("an add failed: %v", err)
		}
	}
	var rows []db.DailyConsumption
	conn.Find(&rows)
	if len(rows) != 1 {
		t.Fatalf("%d rows for one domain and day, want 1", len(rows))
	}
	if rows[0].BytesUsed != 200000 {
		t.Fatalf("bytes %d, want 200000", rows[0].BytesUsed)
	}
}
