package auth

import (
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
