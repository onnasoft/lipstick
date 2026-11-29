package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/OnnaSoft/lipstick/helper"
	"github.com/OnnaSoft/lipstick/server/db"
)

// InviteTTL is how long an invitation to a superuser account can be accepted.
const InviteTTL = 24 * time.Hour

// ErrInviteInvalid is returned for an invitation that is unknown, used, or expired. It says nothing more,
// so the answer does not show which accounts exist.
var ErrInviteInvalid = errors.New("the invitation is not valid or has expired")

func inviteHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateSuperuserInvite creates a superuser account with no password. It returns the token of the
// invitation, shown once: whoever holds it can choose the password, and nobody else ever learns it.
func (s *AdminStore) CreateSuperuserInvite(username string) (string, time.Time, error) {
	if !helper.ValidVisitorUsername(username) {
		return "", time.Time{}, ErrInvalidUsername
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(InviteTTL)
	u := db.AdminUser{
		Username: username, PasswordHash: "", Role: RoleSuperuser, CreatedAt: time.Now(),
		InviteHash: inviteHash(token), InviteExpires: &expires,
	}
	if err := s.db.Create(&u).Error; err != nil {
		return "", time.Time{}, ErrAdminUserExists
	}
	return token, expires, nil
}

// AcceptInvite sets the password of the account the invitation was made for, and ends the invitation:
// it works once. The account then signs in, and sets up its second factor at that login.
func (s *AdminStore) AcceptInvite(token, password string) (string, error) {
	if token == "" {
		return "", ErrInviteInvalid
	}
	var u db.AdminUser
	err := s.db.Where("invite_hash = ? AND invite_expires > ?", inviteHash(token), time.Now()).First(&u).Error
	if err != nil {
		return "", ErrInviteInvalid
	}
	if err := checkNewPassword(password); err != nil {
		return "", err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return "", err
	}
	res := s.db.Model(&db.AdminUser{}).Where("id = ? AND invite_hash = ?", u.ID, u.InviteHash).Updates(map[string]any{
		"password_hash": hash, "invite_hash": "", "invite_expires": nil,
	})
	if res.Error != nil {
		return "", res.Error
	}
	if res.RowsAffected != 1 {
		return "", ErrInviteInvalid
	}
	return u.Username, nil
}
