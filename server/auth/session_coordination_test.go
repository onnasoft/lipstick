package auth

import (
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
)

// Two servers of a cluster share one database. Each has its own AdminStore; the state they keep
// must not be in either process. A session opened on one is valid on the other, and closing it on
// one ends it on the other at once.
func TestSessionsAreCoordinatedThroughTheDatabase(t *testing.T) {
	first, conn := newTestAdminStore(t)
	second := NewAdminStore(conn)
	if err := first.CreateAdminUser("shared", strongPassword, RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	id, _ := first.Login("shared", strongPassword)
	token, _, err := first.NewSession(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := second.Authenticate(token); err != nil {
		t.Fatalf("a session opened on the first server is refused by the second: %v", err)
	}
	if err := first.RevokeAllSessions("shared"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := second.Authenticate(token); err == nil {
		t.Fatal("a session closed on the first server still works on the second")
	}
}

// Wrong passwords counted on one server count on the others: five failures on the first lock the
// name on the second. A success on the second clears the count for all of them.
func TestLoginLockIsSharedAcrossServers(t *testing.T) {
	first, conn := newTestAdminStore(t)
	second := NewAdminStore(conn)
	if err := first.CreateAdminUser("guessed", strongPassword, RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxLoginFailures; i++ {
		if err := first.RecordLoginFailure("guessed"); err != nil {
			t.Fatal(err)
		}
	}
	wait, err := second.LoginBlocked("guessed")
	if err != nil || wait <= 0 {
		t.Fatalf("the second server does not see the lock: wait=%v err=%v", wait, err)
	}
	if wait > LoginLockout {
		t.Fatalf("lock of %v, longer than %v", wait, LoginLockout)
	}

	// The lock ends when its time passes, and a successful login clears the count.
	past := time.Now().Add(-time.Second)
	conn.Model(&db.AdminLoginFailure{}).Where("username = ?", "guessed").Update("locked_until", past)
	if wait, _ := second.LoginBlocked("guessed"); wait != 0 {
		t.Fatalf("an expired lock still blocks: %v", wait)
	}
	if err := second.ClearLoginFailures("guessed"); err != nil {
		t.Fatal(err)
	}
	var n int64
	conn.Model(&db.AdminLoginFailure{}).Where("username = ?", "guessed").Count(&n)
	if n != 0 {
		t.Fatal("the count was not cleared")
	}
}

// Unknown names are counted too, so the lock does not show which names exist.
func TestLoginLockCountsUnknownNames(t *testing.T) {
	store, _ := newTestAdminStore(t)
	for i := 0; i < MaxLoginFailures; i++ {
		_ = store.RecordLoginFailure("nobody-here")
	}
	if wait, err := store.LoginBlocked("nobody-here"); err != nil || wait <= 0 {
		t.Fatalf("an unknown name is not locked: wait=%v err=%v", wait, err)
	}
}
