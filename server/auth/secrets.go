package auth

import (
	"errors"
	"fmt"
	"log"

	"github.com/OnnaSoft/lipstick/server/db"
	"github.com/OnnaSoft/lipstick/server/secrets"
	"gorm.io/gorm"
)

// The labels bind each encrypted value to its column, see secrets.Seal.
const (
	labelAPIKey        = "api_key"
	labelVisitorSecret = "visitor_secret"
)

// openAPIKey returns the clear client key stored for a domain.
func openAPIKey(stored string) (string, error) {
	return secrets.Open(labelAPIKey, stored)
}

// EncryptStoredSecrets encrypts the client keys and visitor secrets that are still clear
// text, for example from before encryption was enabled. It runs in one transaction and can
// be run again: values already encrypted are left alone. It returns how many it encrypted.
func EncryptStoredSecrets(conn *gorm.DB) (int, error) {
	encrypted := 0
	err := conn.Transaction(func(tx *gorm.DB) error {
		var domains []db.Domain
		if err := tx.Find(&domains).Error; err != nil {
			return err
		}
		for _, d := range domains {
			if d.ApiKey == "" || secrets.IsSealed(d.ApiKey) {
				continue
			}
			sealed, err := secrets.Seal(labelAPIKey, d.ApiKey)
			if err != nil {
				return err
			}
			if err := tx.Model(&db.Domain{}).Where("id = ?", d.ID).Update("api_key", sealed).Error; err != nil {
				return err
			}
			encrypted++
		}

		var users []db.VisitorUser
		if err := tx.Find(&users).Error; err != nil {
			return err
		}
		for _, u := range users {
			if u.Secret == "" || secrets.IsSealed(u.Secret) {
				continue
			}
			sealed, err := secrets.Seal(labelVisitorSecret, u.Secret)
			if err != nil {
				return err
			}
			if err := tx.Model(&db.VisitorUser{}).Where("id = ?", u.ID).Update("secret", sealed).Error; err != nil {
				return err
			}
			encrypted++
		}
		return nil
	})
	return encrypted, err
}

// HasSealedData reports whether the database holds any encrypted client key or visitor secret.
// If it does, the key that encrypts them must already exist.
func HasSealedData(conn *gorm.DB) (bool, error) {
	var n int64
	if err := conn.Model(&db.Domain{}).Where("api_key LIKE ?", secrets.Prefix+"%").Count(&n).Error; err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	if err := conn.Model(&db.VisitorUser{}).Where("secret LIKE ?", secrets.Prefix+"%").Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// LoadSecretKey installs the key that encrypts client keys and visitor secrets.
//   - If the key file exists, it is loaded.
//   - If it is missing and this is a cluster, the server refuses to start. The key must be copied
//     from another server; a cluster server never creates one, so the servers cannot diverge.
//   - If it is missing on a single server, a new key is created. If the database already holds
//     encrypted client keys or visitor secrets, they were encrypted with the lost key and cannot
//     be read any more: a warning says so, and those keys and secrets must be set again.
//
// It reports whether it created the file, so the caller can tell the operator to back it up.
func LoadSecretKey(conn *gorm.DB, keyFile string, cluster bool) (created bool, err error) {
	err = secrets.Load(keyFile)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, secrets.ErrKeyMissing) {
		return false, err
	}
	if cluster {
		return false, fmt.Errorf("the key file %s is missing. A cluster server must be given a copy of the key the other servers use; it is never created here", keyFile)
	}
	sealed, err := HasSealedData(conn)
	if err != nil {
		return false, err
	}
	if err := secrets.Create(keyFile); err != nil {
		return false, err
	}
	if sealed {
		log.Printf("WARNING: the key file %s was missing and a new key was created, but the database holds client keys and visitor secrets encrypted with the old one. They cannot be read: set those client keys and visitor secrets again.", keyFile)
	}
	return true, nil
}
