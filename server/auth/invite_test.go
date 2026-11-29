package auth

import (
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
)

// The invited account has no password until the invitation is accepted, and the invitation works once.
func TestInvitationSetsThePasswordOnce(t *testing.T) {
	store, conn := newTestAdminStore(t)
	token, _, err := store.CreateSuperuserInvite("newboss")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Login("newboss", ""); err == nil {
		t.Fatal("an invited account signed in with no password")
	}
	if _, err := store.AcceptInvite(token, "short"); err == nil {
		t.Fatal("a short password was accepted with the invitation")
	}
	name, err := store.AcceptInvite(token, strongPassword)
	if err != nil || name != "newboss" {
		t.Fatalf("accept: %q %v", name, err)
	}
	if _, err := store.Login("newboss", strongPassword); err != nil {
		t.Fatalf("the chosen password does not sign in: %v", err)
	}
	if _, err := store.AcceptInvite(token, "another-long-password"); err != ErrInviteInvalid {
		t.Fatalf("the invitation worked twice: %v", err)
	}
	var u db.AdminUser
	conn.Where("username = ?", "newboss").First(&u)
	if u.InviteHash != "" || u.InviteExpires != nil {
		t.Fatal("the invitation is still on the account")
	}
}

// An invitation that has passed its time does nothing.
func TestExpiredInvitationIsRefused(t *testing.T) {
	store, conn := newTestAdminStore(t)
	token, _, err := store.CreateSuperuserInvite("late")
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute)
	conn.Model(&db.AdminUser{}).Where("username = ?", "late").Update("invite_expires", past)
	if _, err := store.AcceptInvite(token, strongPassword); err != ErrInviteInvalid {
		t.Fatalf("an expired invitation was accepted: %v", err)
	}
}

// The name of a pending invitation is taken like any account name.
func TestInvitationNameMustBeFree(t *testing.T) {
	store, _ := newTestAdminStore(t)
	if _, _, err := store.CreateSuperuserInvite("taken"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CreateSuperuserInvite("taken"); err != ErrAdminUserExists {
		t.Fatalf("a second invitation for the same name: %v", err)
	}
}
