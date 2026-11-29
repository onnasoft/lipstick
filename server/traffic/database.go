package traffic

import (
	"fmt"
	"time"

	"github.com/OnnaSoft/lipstick/server/config"
	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// updateDatabase adds bytes to today's counter of a domain. It returns an error
// instead of stopping the process, so the caller can keep the bytes for later.
func (tm *TrafficManager) updateDatabase(domain string, traffic int64) error {
	conf, err := config.GetConfig()
	if err != nil {
		return fmt.Errorf("cannot read configuration: %w", err)
	}

	connection, err := db.GetConnection(conf.Database)
	if err != nil {
		return fmt.Errorf("cannot connect to database: %w", err)
	}
	return addDailyBytes(connection, domain, traffic, time.Now())
}

// addDailyBytes adds bytes to the day's row of a domain, creating the row if it is the first traffic of
// the day. It is one statement: two servers adding at the same time both land in the one row, because
// the row is unique per domain and day, and neither server reads the other's number first.
func addDailyBytes(connection *gorm.DB, domain string, traffic int64, now time.Time) error {
	today := now.Truncate(24 * time.Hour)
	row := db.DailyConsumption{
		Domain:    domain,
		Date:      today,
		Month:     today.Format("2006-01"),
		BytesUsed: traffic,
	}
	err := connection.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "domain"}, {Name: "date"}},
		DoUpdates: clause.Assignments(map[string]any{"bytes_used": gorm.Expr("daily_consumptions.bytes_used + ?", traffic)}),
	}).Create(&row).Error
	if err != nil {
		return fmt.Errorf("cannot add to daily consumption: %w", err)
	}
	return nil
}
