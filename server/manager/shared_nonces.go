package manager

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"github.com/OnnaSoft/lipstick/logger"
	"github.com/OnnaSoft/lipstick/server/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// dbNonceStore keeps the accepted signed visitor requests in the shared database, so a request
// accepted by one server of a cluster is refused by the others too. When the database cannot answer,
// the request is refused: a replay cannot be ruled out, so it is not accepted.
type dbNonceStore struct {
	conn      *gorm.DB
	mu        sync.Mutex
	lastPrune time.Time
}

// take records key until expires. It reports false if key is already recorded or cannot be recorded.
func (s *dbNonceStore) take(key string, expires time.Time) bool {
	sum := sha256.Sum256([]byte(key))
	row := db.VisitorNonce{Key: hex.EncodeToString(sum[:]), ExpiresAt: expires}
	res := s.conn.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if res.Error != nil {
		logger.Default.Error("cannot record a signed request; refusing it:", res.Error)
		return false
	}
	s.prune()
	return res.RowsAffected == 1
}

// prune deletes the requests whose window has closed, at most once a minute.
func (s *dbNonceStore) prune() {
	s.mu.Lock()
	due := time.Since(s.lastPrune) > time.Minute
	if due {
		s.lastPrune = time.Now()
	}
	s.mu.Unlock()
	if due {
		if err := s.conn.Where("expires_at < ?", time.Now()).Delete(&db.VisitorNonce{}).Error; err != nil {
			logger.Default.Error("cannot remove old signed requests:", err)
		}
	}
}

// SetSharedNonceStore keeps the accepted signed visitor requests in the database, so every server
// of the cluster refuses a request another server has accepted. Without it they are kept in this
// process only.
func (manager *Manager) SetSharedNonceStore(conn *gorm.DB) {
	manager.sharedNonces = &dbNonceStore{conn: conn}
}

// takeSignedNonce records an accepted signed request. It uses the shared store when there is one.
func (manager *Manager) takeSignedNonce(key string, expires time.Time) bool {
	if manager.sharedNonces != nil {
		return manager.sharedNonces.take(key, expires)
	}
	return manager.visitorNonces.take(key, expires)
}
