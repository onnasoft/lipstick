package auth

import (
	"errors"
	"sync"
	"time"
)

// ErrDomainNotFound is returned when no domain has the requested name.
var ErrDomainNotFound = errors.New("domain not found")

type Domain struct {
	ID                       uint   `json:"id"`
	Name                     string `json:"name"`
	ApiKey                   string `json:"apiKey"`
	KeyHint                  string `json:"keyHint"` // the short form of ApiKey, see KeyHint
	AllowMultipleConnections bool   `json:"allowMultipleConnections"`
	Passthrough              bool   `json:"passthrough"`
	AuthLatched              bool   `json:"authLatched"`
	AllowedCIDRs             string `json:"-"` // exposed as a list by the admin API
	// BandwidthBytesPerSecond and MonthlyQuotaBytes: 0 means the server default.
	BandwidthBytesPerSecond int64 `json:"bandwidthBytesPerSecond"`
	MonthlyQuotaBytes       int64 `json:"monthlyQuotaBytes"`
	// Disabled domains refuse their client and answer their visitors with 503.
	Disabled bool `json:"disabled"`
	// LastConnectedAt and LastClientIP describe the last tunnel set up for the domain.
	LastConnectedAt *time.Time `json:"-"`
	LastClientIP    string     `json:"-"`
}

type AuthManager interface {
	GetDomains() ([]*Domain, error)
	GetDomain(domain string) (*Domain, error)
	AddDomain(domain *Domain) error
	UpdateDomain(domain *Domain) error
	DelDomain(id uint) error
	// SetDomainDisabled turns a domain off or on. ErrDomainNotFound if it does not exist.
	SetDomainDisabled(name string, disabled bool) error

	// Visitor authentication. See visitor.go.
	AddVisitorUser(domain, username, secret string) (string, error)
	RotateVisitorUser(domain, username string) (string, error)
	DeleteVisitorUser(domain, username string) error
	VisitorUserSecret(domain, username string) (string, error)
	ListVisitorUsers(domain string) ([]string, error)
	AddVisitorToken(domain, name string, methods, prefixes []string) (string, error)
	RevokeVisitorToken(domain string, id uint) error
	FindVisitorToken(domain, token string) (*VisitorToken, error)
	ListVisitorTokens(domain string) ([]VisitorToken, error)
	CountVisitorCredentials(domain string) (int, error)
	SetAuthLatched(domain string, latched bool) error
	// RecordClientConnection stores when a client of the domain connected and from where.
	RecordClientConnection(domain, ip string, at time.Time) error
}

var (
	sharedOnce    sync.Once
	sharedManager AuthManager
)

// MakeAuthManager returns the one auth manager of the process. The admin API and
// the proxy must share it: each keeps a cache of domains, and an update made
// through one would otherwise leave the other serving the old value until the
// cache expired. This is the bug that kept passthrough on after it was turned off.
func MakeAuthManager() AuthManager {
	sharedOnce.Do(func() {
		sharedManager = NewPostgresAuthManager()
	})
	return sharedManager
}
