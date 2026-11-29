package admin

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Two servers on one database: the wrong passwords given to one lock the name on the other, because
// the count is kept in the database, not in either process.
func TestLoginLockIsSharedBetweenAdminServers(t *testing.T) {
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "shared.db")), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.AutoMigrate(&db.AdminUser{}, &db.AdminSession{}, &db.AdminLoginFailure{}); err != nil {
		t.Fatal(err)
	}
	if err := auth.NewAdminStore(conn).CreateAdminUser("tester", "tester-password-long", auth.RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	newServer := func() *Admin {
		a := &Admin{store: auth.NewAdminStore(conn)}
		a.SetAudit(newMemAudit())
		configureRouter(a)
		return a
	}
	first, second := newServer(), newServer()

	for i := 0; i < auth.MaxLoginFailures; i++ {
		postLogin(first, `{"username":"tester","password":"nope"}`)
	}
	rec := postLogin(second, `{"username":"tester","password":"tester-password-long"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("right password on the second server while locked by the first: %d, want 429", rec.Code)
	}
}
