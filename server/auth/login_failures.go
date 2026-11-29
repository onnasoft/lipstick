package auth

import (
	"errors"
	"time"

	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MaxLoginFailures wrong passwords lock an account name for LoginLockout. A success clears the count.
const (
	MaxLoginFailures = 5
	LoginLockout     = 15 * time.Minute
)

// LoginBlocked returns how long the name must still wait, or 0. An error means the database could
// not answer; the caller must then refuse the login, not guess.
func (s *AdminStore) LoginBlocked(username string) (time.Duration, error) {
	var f db.AdminLoginFailure
	err := s.db.Where("username = ?", username).First(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if f.LockedUntil != nil {
		if wait := time.Until(*f.LockedUntil); wait > 0 {
			return wait, nil
		}
	}
	return 0, nil
}

// RecordLoginFailure counts a wrong password. Once the count reaches MaxLoginFailures the name is
// locked for LoginLockout from now; every further failure extends the lock.
func (s *AdminStore) RecordLoginFailure(username string) error {
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&db.AdminLoginFailure{Username: username}).Error; err != nil {
		return err
	}
	if err := s.db.Model(&db.AdminLoginFailure{}).Where("username = ?", username).
		Update("fails", gorm.Expr("fails + 1")).Error; err != nil {
		return err
	}
	return s.db.Model(&db.AdminLoginFailure{}).Where("username = ? AND fails >= ?", username, MaxLoginFailures).
		Update("locked_until", time.Now().Add(LoginLockout)).Error
}

// ClearLoginFailures forgets the count for a name, after a successful login.
func (s *AdminStore) ClearLoginFailures(username string) error {
	return s.db.Where("username = ?", username).Delete(&db.AdminLoginFailure{}).Error
}
