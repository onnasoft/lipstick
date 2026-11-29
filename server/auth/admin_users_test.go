package auth

import (
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const strongPassword = "correct-horse-battery"

func newTestAdminStore(t *testing.T) (*AdminStore, *gorm.DB) {
	t.Helper()
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "admin.db")), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.AutoMigrate(&db.AdminUser{}, &db.AdminSession{}, &db.AdminLoginFailure{}, &db.AdminRecoveryCode{}); err != nil {
		t.Fatal(err)
	}
	return NewAdminStore(conn), conn
}

func TestAdminLoginAndSession(t *testing.T) {
	s, _ := newTestAdminStore(t)
	if err := s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	id, err := s.Login("jtorres", strongPassword)
	if err != nil {
		t.Fatalf("right password: %v", err)
	}
	token, expires, err := s.NewSession(id)
	if err != nil {
		t.Fatal(err)
	}
	if until := time.Until(expires); until < AdminSessionTTL-time.Minute || until > AdminSessionTTL {
		t.Fatalf("session lifetime %v, want about %v", until, AdminSessionTTL)
	}
	if user, role, err := s.Authenticate(token); err != nil || user != "jtorres" || role != RoleSuperuser {
		t.Fatalf("session did not authenticate: %q %v", user, err)
	}
	if _, _, err := s.Authenticate(token + "x"); err == nil {
		t.Fatal("altered token accepted")
	}
	if err := s.Logout(token); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(token); err == nil {
		t.Fatal("token still works after logout")
	}
}

func TestAdminLoginRefusesWrongPasswordAndUnknownUser(t *testing.T) {
	s, _ := newTestAdminStore(t)
	s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser)
	if _, err := s.Login("jtorres", "wrong-password-here"); err != ErrBadLogin {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := s.Login("nobody", strongPassword); err != ErrBadLogin {
		t.Fatalf("unknown user: %v", err)
	}
}

// A disabled account cannot log in, and its live sessions stop working at once.
func TestDisablingEndsSessionsAndBlocksLogin(t *testing.T) {
	s, _ := newTestAdminStore(t)
	s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser)
	s.CreateAdminUser("segundo", strongPassword, RoleSuperuser) // a second one may be disabled
	id, _ := s.Login("jtorres", strongPassword)
	token, _, _ := s.NewSession(id)
	if err := s.SetAdminDisabled("jtorres", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(token); err == nil {
		t.Fatal("session survived disabling")
	}
	if _, err := s.Login("jtorres", strongPassword); err != ErrBadLogin {
		t.Fatalf("disabled account logged in: %v", err)
	}
	s.SetAdminDisabled("jtorres", false)
	if _, err := s.Login("jtorres", strongPassword); err != nil {
		t.Fatalf("re-enabled account cannot log in: %v", err)
	}
}

// Resetting the password ends every session of that account.
func TestPasswordResetEndsSessions(t *testing.T) {
	s, _ := newTestAdminStore(t)
	s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser)
	id, _ := s.Login("jtorres", strongPassword)
	token, _, _ := s.NewSession(id)
	if err := s.ResetAdminPassword("jtorres", "a-brand-new-password"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(token); err == nil {
		t.Fatal("session survived a password reset")
	}
	if _, err := s.Login("jtorres", strongPassword); err != ErrBadLogin {
		t.Fatal("old password still works")
	}
	if _, err := s.Login("jtorres", "a-brand-new-password"); err != nil {
		t.Fatalf("new password refused: %v", err)
	}
}

func TestExpiredSessionIsRefused(t *testing.T) {
	s, conn := newTestAdminStore(t)
	s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser)
	id, _ := s.Login("jtorres", strongPassword)
	token, _, _ := s.NewSession(id)
	conn.Model(&db.AdminSession{}).Where("user_id = ?", id).Update("expires_at", time.Now().Add(-time.Second))
	if _, _, err := s.Authenticate(token); err == nil {
		t.Fatal("expired session accepted")
	}
}

// The database holds hashes only: neither the password nor the token is stored.
func TestSecretsAreNotStoredInClear(t *testing.T) {
	s, conn := newTestAdminStore(t)
	s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser)
	id, _ := s.Login("jtorres", strongPassword)
	token, _, _ := s.NewSession(id)
	var user db.AdminUser
	conn.First(&user)
	var sess db.AdminSession
	conn.First(&sess)
	if user.PasswordHash == strongPassword || sess.TokenHash == token {
		t.Fatal("a secret is stored in clear")
	}
}

func TestCreateRefusesBadInput(t *testing.T) {
	s, _ := newTestAdminStore(t)
	if err := s.CreateAdminUser("bad name", strongPassword, RoleSuperuser); err != ErrInvalidUsername {
		t.Fatalf("username: %v", err)
	}
	if err := s.CreateAdminUser("jtorres", "short", RoleSuperuser); err != ErrPasswordTooShort {
		t.Fatalf("short password: %v", err)
	}
	if err := s.CreateAdminUser("jtorres", strongPassword, "root"); err != ErrInvalidRole {
		t.Fatalf("role: %v", err)
	}
	s.CreateAdminUser("jtorres", strongPassword, RoleOperator)
	if err := s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser); err != ErrAdminUserExists {
		t.Fatalf("duplicate: %v", err)
	}
	users, _ := s.ListAdminUsers()
	if len(users) != 1 || users[0].Role != RoleOperator || users[0].Username != "jtorres" {
		t.Fatalf("list %+v", users)
	}
}

func TestLastActiveSuperuserCannotBeDisabledOrDemoted(t *testing.T) {
	s, _ := newTestAdminStore(t)
	s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser)
	s.CreateAdminUser("operador", strongPassword, RoleOperator)
	if err := s.SetAdminDisabled("jtorres", true); err != ErrLastSuperuser {
		t.Fatalf("disabling the only superuser: %v", err)
	}
	if err := s.SetAdminRole("jtorres", RoleOperator); err != ErrLastSuperuser {
		t.Fatalf("demoting the only superuser: %v", err)
	}
	s.CreateAdminUser("segundo", strongPassword, RoleSuperuser)
	if err := s.SetAdminRole("jtorres", RoleOperator); err != nil {
		t.Fatalf("demoting with another superuser present: %v", err)
	}
	if err := s.SetAdminRole("operador", "root"); err != ErrInvalidRole {
		t.Fatalf("invalid role: %v", err)
	}
}

func TestChangeOwnPasswordNeedsTheCurrentOne(t *testing.T) {
	s, _ := newTestAdminStore(t)
	s.CreateAdminUser("jtorres", strongPassword, RoleSuperuser)
	id, _ := s.Login("jtorres", strongPassword)
	token, _, _ := s.NewSession(id)
	if err := s.ChangeOwnPassword("jtorres", "wrong-current-one", "a-brand-new-password"); err != ErrWrongPassword {
		t.Fatalf("wrong current password: %v", err)
	}
	if _, _, err := s.Authenticate(token); err != nil {
		t.Fatal("a refused change must not end the session")
	}
	if err := s.ChangeOwnPassword("jtorres", strongPassword, "a-brand-new-password"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Authenticate(token); err == nil {
		t.Fatal("session survived a password change")
	}
	if _, err := s.Login("jtorres", "a-brand-new-password"); err != nil {
		t.Fatalf("new password refused: %v", err)
	}
}

// A name that does not exist must take as long to refuse as a wrong password for a real account,
// so the answer does not reveal which names exist. The check takes the median of several runs, and
// compares the two with a generous margin, because timing on a loaded machine is noisy.
func TestLoginTimeDoesNotRevealUnknownNames(t *testing.T) {
	store, _ := newTestAdminStore(t)
	if err := store.CreateAdminUser("realuser", strongPassword, RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	median := func(name, password string) time.Duration {
		var samples []time.Duration
		for i := 0; i < 5; i++ {
			start := time.Now()
			store.Login(name, password)
			samples = append(samples, time.Since(start))
		}
		sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
		return samples[len(samples)/2]
	}
	wrongPassword := median("realuser", "wrong-password")
	unknownName := median("nobody-here", "wrong-password")
	if unknownName < wrongPassword/2 {
		t.Fatalf("unknown name answers in %v, a wrong password for a real account in %v: the timing reveals the name", unknownName, wrongPassword)
	}
}

// Closing all sessions ends every token of that account, and nothing else: another account keeps
// its sessions. An unknown account is an error, not a silent success.
func TestRevokeAllSessionsEndsEveryTokenOfTheAccount(t *testing.T) {
	store, _ := newTestAdminStore(t)
	for _, name := range []string{"first", "second"} {
		if err := store.CreateAdminUser(name, strongPassword, RoleSuperuser); err != nil {
			t.Fatal(err)
		}
	}
	open := func(name string) []string {
		var tokens []string
		for i := 0; i < 2; i++ {
			id, err := store.Login(name, strongPassword)
			if err != nil {
				t.Fatal(err)
			}
			token, _, err := store.NewSession(id)
			if err != nil {
				t.Fatal(err)
			}
			tokens = append(tokens, token)
		}
		return tokens
	}
	firstTokens := open("first")
	secondTokens := open("second")

	if err := store.RevokeAllSessions("first"); err != nil {
		t.Fatal(err)
	}
	for _, token := range firstTokens {
		if _, _, err := store.Authenticate(token); err == nil {
			t.Fatal("a session of the closed account still works")
		}
	}
	for _, token := range secondTokens {
		if _, _, err := store.Authenticate(token); err != nil {
			t.Fatalf("another account lost a session: %v", err)
		}
	}
	if err := store.RevokeAllSessions("nobody"); err == nil {
		t.Fatal("closing the sessions of an unknown account reported success")
	}
}

// A session that goes unused for AdminSessionIdle is refused, and a use renews it. The absolute
// lifetime still applies to a session that is kept in use.
func TestAdminSessionEndsWhenIdleAndUseRenewsIt(t *testing.T) {
	store, conn := newTestAdminStore(t)
	if err := store.CreateAdminUser("idler", strongPassword, RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	id, _ := store.Login("idler", strongPassword)
	token, _, err := store.NewSession(id)
	if err != nil {
		t.Fatal(err)
	}
	setLastUse := func(at time.Time) {
		if err := conn.Model(&db.AdminSession{}).Where("token_hash = ?", HashToken(token)).Update("last_used_at", at).Error; err != nil {
			t.Fatal(err)
		}
	}

	// Recently used: accepted, and the use is recorded.
	setLastUse(time.Now().Add(-5 * time.Minute))
	if _, _, err := store.Authenticate(token); err != nil {
		t.Fatalf("a session used 5 minutes ago was refused: %v", err)
	}
	var rec db.AdminSession
	conn.Where("token_hash = ?", HashToken(token)).First(&rec)
	if rec.LastUsedAt == nil || time.Since(*rec.LastUsedAt) > time.Minute {
		t.Fatal("the use did not renew the session")
	}

	// Idle past the limit: refused, even though the absolute lifetime has not passed.
	setLastUse(time.Now().Add(-AdminSessionIdle - time.Minute))
	if _, _, err := store.Authenticate(token); err == nil {
		t.Fatal("a session idle for longer than the limit still worked")
	}

	// The absolute lifetime ends a session even when it is in use.
	token2, _, _ := store.NewSession(id)
	conn.Model(&db.AdminSession{}).Where("token_hash = ?", HashToken(token2)).Update("expires_at", time.Now().Add(-time.Second))
	if _, _, err := store.Authenticate(token2); err == nil {
		t.Fatal("a session past its absolute lifetime still worked")
	}
}

// A session made before the last-use column existed (no value) counts from its creation.
func TestSessionWithoutLastUseCountsFromCreation(t *testing.T) {
	store, conn := newTestAdminStore(t)
	if err := store.CreateAdminUser("old", strongPassword, RoleSuperuser); err != nil {
		t.Fatal(err)
	}
	id, _ := store.Login("old", strongPassword)
	token, _, _ := store.NewSession(id)
	conn.Model(&db.AdminSession{}).Where("token_hash = ?", HashToken(token)).Updates(map[string]any{
		"last_used_at": nil,
		"created_at":   time.Now().Add(-AdminSessionIdle - time.Minute),
	})
	if _, _, err := store.Authenticate(token); err == nil {
		t.Fatal("an old session with no last use was still accepted")
	}
}
