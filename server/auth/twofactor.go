package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
	"github.com/OnnaSoft/lipstick/server/secrets"
	"gorm.io/gorm"
)

// Two-factor authentication for superusers. The TOTP secret is encrypted at rest, like the client
// keys. Recovery codes are kept as hashes and each works once.
const (
	labelTOTP          = "admin_totp"
	recoveryCodeCount  = 10
	recoveryCodeLength = 10
)

var (
	ErrTwoFactorNotSetUp = errors.New("two-factor authentication is not set up for this account")
	ErrTwoFactorActive   = errors.New("two-factor authentication is already active for this account")
	ErrInvalidCode       = errors.New("the code is not valid")
)

// BeginTwoFactorSetup creates a new secret for an account that does not have an active second factor
// yet, and returns it with the address an authenticator app reads it from. A new call replaces the
// secret that was not yet confirmed.
func (s *AdminStore) BeginTwoFactorSetup(username string) (secret, uri string, err error) {
	u, err := s.findUser(username)
	if err != nil {
		return "", "", err
	}
	if u.TwoFactorActive {
		return "", "", ErrTwoFactorActive
	}
	secret, err = newTOTPSecret()
	if err != nil {
		return "", "", err
	}
	sealed, err := secrets.Seal(labelTOTP, secret)
	if err != nil {
		return "", "", err
	}
	if err := s.db.Model(&db.AdminUser{}).Where("id = ?", u.ID).
		Updates(map[string]any{"two_factor_secret": sealed, "two_factor_step": 0}).Error; err != nil {
		return "", "", err
	}
	return secret, otpauthURI(username, secret), nil
}

// ConfirmTwoFactor activates the second factor when the code proves the authenticator has the secret.
// It returns the recovery codes, shown once; they are stored only as hashes.
func (s *AdminStore) ConfirmTwoFactor(username, code string) ([]string, error) {
	u, err := s.findUser(username)
	if err != nil {
		return nil, err
	}
	if u.TwoFactorActive {
		return nil, ErrTwoFactorActive
	}
	if u.TwoFactorSecret == "" {
		return nil, ErrTwoFactorNotSetUp
	}
	secret, err := secrets.Open(labelTOTP, u.TwoFactorSecret)
	if err != nil {
		return nil, err
	}
	if _, ok := verifyTOTP(secret, code, time.Now(), 0); !ok {
		return nil, ErrInvalidCode
	}
	codes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", u.ID).Delete(&db.AdminRecoveryCode{}).Error; err != nil {
			return err
		}
		for _, c := range codes {
			if err := tx.Create(&db.AdminRecoveryCode{UserID: u.ID, CodeHash: hashRecoveryCode(c)}).Error; err != nil {
				return err
			}
		}
		// The step is not recorded here: the confirmation is typed in the terminal, not at a login.
		// Recording it would refuse the code the app shows for the next login in the same 30 seconds.
		return tx.Model(&db.AdminUser{}).Where("id = ?", u.ID).
			Updates(map[string]any{"two_factor_active": true}).Error
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// TwoFactorActive reports whether a login for the account needs a second factor.
func (s *AdminStore) TwoFactorActive(username string) (bool, error) {
	u, err := s.findUser(username)
	if err != nil {
		return false, err
	}
	return u.TwoFactorActive, nil
}

// VerifyTwoFactor accepts a current authenticator code, or an unused recovery code. An authenticator
// code is accepted once: the step it matched is recorded, and a step at or before it is refused.
func (s *AdminStore) VerifyTwoFactor(username, code string) error {
	u, err := s.findUser(username)
	if err != nil {
		return ErrInvalidCode
	}
	if !u.TwoFactorActive {
		return ErrTwoFactorNotSetUp
	}
	if step, ok := s.matchTOTP(u, code); ok {
		res := s.db.Model(&db.AdminUser{}).Where("id = ? AND two_factor_step < ?", u.ID, step).
			Update("two_factor_step", step)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 1 {
			return nil
		}
		return ErrInvalidCode
	}
	now := time.Now()
	res := s.db.Model(&db.AdminRecoveryCode{}).
		Where("user_id = ? AND code_hash = ? AND used_at IS NULL", u.ID, hashRecoveryCode(normalizeRecoveryCode(code))).
		Update("used_at", &now)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 1 {
		return nil
	}
	return ErrInvalidCode
}

// RegenerateRecoveryCodes replaces the recovery codes. It needs a current authenticator code, not a
// recovery code, and it returns the new codes once.
func (s *AdminStore) RegenerateRecoveryCodes(username, code string) ([]string, error) {
	u, err := s.findUser(username)
	if err != nil {
		return nil, ErrInvalidCode
	}
	if !u.TwoFactorActive {
		return nil, ErrTwoFactorNotSetUp
	}
	step, ok := s.matchTOTP(u, code)
	if !ok {
		return nil, ErrInvalidCode
	}
	codes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", u.ID).Delete(&db.AdminRecoveryCode{}).Error; err != nil {
			return err
		}
		for _, c := range codes {
			if err := tx.Create(&db.AdminRecoveryCode{UserID: u.ID, CodeHash: hashRecoveryCode(c)}).Error; err != nil {
				return err
			}
		}
		return tx.Model(&db.AdminUser{}).Where("id = ? AND two_factor_step < ?", u.ID, step).
			Update("two_factor_step", step).Error
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// ResetTwoFactor removes the second factor of an account: its secret, its recovery codes, and every
// session it has. The account must set the factor up again before its next login. It is the
// superuser's recovery path, run from the server console.
func (s *AdminStore) ResetTwoFactor(username string) error {
	u, err := s.findUser(username)
	if err != nil {
		return err
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", u.ID).Delete(&db.AdminRecoveryCode{}).Error; err != nil {
			return err
		}
		return tx.Model(&db.AdminUser{}).Where("id = ?", u.ID).Updates(map[string]any{
			"two_factor_secret": "", "two_factor_active": false, "two_factor_step": 0,
		}).Error
	})
	if err != nil {
		return err
	}
	return s.revokeSessions(u.ID)
}

// matchTOTP checks a code against the account's authenticator secret.
func (s *AdminStore) matchTOTP(u db.AdminUser, code string) (int64, bool) {
	secret, err := secrets.Open(labelTOTP, u.TwoFactorSecret)
	if err != nil {
		return 0, false
	}
	return verifyTOTP(secret, code, time.Now(), u.TwoFactorStep)
}

// newRecoveryCodes returns recoveryCodeCount codes, each shown as XXXXX-XXXXX.
func newRecoveryCodes() ([]string, error) {
	codes := make([]string, 0, recoveryCodeCount)
	for len(codes) < recoveryCodeCount {
		raw := make([]byte, recoveryCodeLength)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		s := b32.EncodeToString(raw)[:recoveryCodeLength]
		codes = append(codes, s[:5]+"-"+s[5:])
	}
	return codes, nil
}

// normalizeRecoveryCode makes the code as typed comparable with the stored form.
func normalizeRecoveryCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(code), "-", ""), " ", ""))
}

func hashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeRecoveryCode(code)))
	return hex.EncodeToString(sum[:])
}

// DeleteUnenrolledAdminUser removes an account whose second factor was never confirmed. It refuses an
// account that has one: those are removed only by hand, through the admin list, never by this.
func (s *AdminStore) DeleteUnenrolledAdminUser(username string) error {
	u, err := s.findUser(username)
	if err != nil {
		return err
	}
	if u.TwoFactorActive {
		return errors.New("the account has its second factor; it is not removed here")
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", u.ID).Delete(&db.AdminSession{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", u.ID).Delete(&db.AdminRecoveryCode{}).Error; err != nil {
			return err
		}
		return tx.Delete(&db.AdminUser{}, u.ID).Error
	})
}
