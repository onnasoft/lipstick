package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/OnnaSoft/lipstick/server/limits"
	"sync"

	"gopkg.in/yaml.v3"
)

type ProxyConfig struct {
	Address string `yaml:"address"`
	// UDP also opens a DTLS proxy on the same address and port number. Visitors
	// speak DTLS with the server's certificate, and the SNI picks the domain, as
	// the TLS proxy does. Off by default.
	UDP bool `yaml:"udp"`
}

type ManagerConfig struct {
	Address string `yaml:"address"`
}

type AdminConfig struct {
	Address string `yaml:"address"`
}

type NatsConfig struct {
	URL string `yaml:"url"`
	// Username and Password, or Token, authenticate this server to NATS.
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Token    string `yaml:"token"`
	// CAFile is the CA that signs the NATS server's certificate, for tls:// URLs.
	CAFile string `yaml:"ca_file"`
}

type TLSConfig struct {
	CertificatePath string `yaml:"certificate_path"`
	KeyPath         string `yaml:"key_path"`
}

type DatabaseConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	Database string `yaml:"database"`
	SSLMode  string `yaml:"ssl_mode"`
	// BackupDir receives the copy of the database taken before migrations change it.
	// Empty means "backups", relative to the working directory.
	BackupDir string `yaml:"backup_dir"`
}

// SecretsConfig says where the key that encrypts client keys and visitor secrets is kept.
// The file must not be in the database, and must be backed up with it: without the key the
// stored secrets cannot be read.
type SecretsConfig struct {
	KeyFile string `yaml:"key_file"` // default: secret.key, in the working directory
}

type RedisConfig struct {
	Host         string `yaml:"host"`
	Port         int    `yaml:"port"`
	Password     string `yaml:"password"`
	Database     int    `yaml:"database"`
	PoolSize     int    `yaml:"pool_size"`
	MinIdleConns int    `yaml:"min_idle_conns"`
	PoolTimeout  int    `yaml:"pool_timeout"`
}

type AppConfig struct {
	// AdminSecretKey is no longer used: admin accounts are created from the console
	// (lipstick-server admin create). It is still accepted so existing files load; the
	// server warns about it.
	AdminSecretKey string `yaml:"admin_secret_key"`
	// Debug turns on debug logging, a larger database pool and the pprof endpoint on :6060.
	Debug    bool           `yaml:"debug"`
	Proxy    ProxyConfig    `yaml:"proxy"`
	Manager  ManagerConfig  `yaml:"manager"`
	Admin    AdminConfig    `yaml:"admin"`
	TLS      TLSConfig      `yaml:"tls"`
	Database DatabaseConfig `yaml:"database"`
	Redis    RedisConfig    `yaml:"redis"`
	Secrets  SecretsConfig  `yaml:"secrets"`
	Nats     NatsConfig     `yaml:"nats"`
	// Limits bound visitors and admin requests. Zero disables a limit; see server/limits.
	Limits LimitsConfig `yaml:"limits"`
	// Logging chooses the log format. See logger.
	Logging LoggingConfig `yaml:"logging"`

	// IntranetPorts reserves plain-TCP ports for services that cannot speak TLS.
	// Clients ask for a port; the server decides whether it may open it, and
	// from which networks. Absent means disabled.
	IntranetPorts *IntranetPortsConfig `yaml:"intranet_ports"`

	// Cluster lets several servers share domains. Absent means a single server.
	// Every server of the cluster uses the same database and NATS, and the same
	// certificate (or certificates from the CA in ca_file).
	Cluster *ClusterConfig `yaml:"cluster"`
}

// ClusterConfig describes this server to the others.
type ClusterConfig struct {
	// AdvertiseAddress is the host:port other servers use to reach this server's
	// manager port, for example "server-a.internal:5051".
	AdvertiseAddress string `yaml:"advertise_address"`
	// CAFile is the CA that signs the other servers' certificates. Empty means
	// this server's own certificate is the trusted one.
	CAFile string `yaml:"ca_file"`
}

// IntranetPortsConfig is the policy for intranet ports. The server owns it: a
// client can only ask for a port inside the range and for its own domain.
type IntranetPortsConfig struct {
	// BindAddress is the intranet interface where reserved ports listen. A
	// wildcard address is refused, so the ports cannot face the internet.
	BindAddress string `yaml:"bind_address"`
	// PortRange is [min, max], inclusive.
	PortRange []int `yaml:"port_range"`
	// Domains lists the domains allowed to reserve a port, with the networks
	// that may connect to it.
	Domains []IntranetDomainConfig `yaml:"domains"`
}

// IntranetDomainConfig is the policy for one domain.
type IntranetDomainConfig struct {
	Name         string   `yaml:"name"`
	AllowedCIDRs []string `yaml:"allowed_cidrs"`
}

// DomainNetworks returns the parsed networks of a domain. Validate has already
// checked them.
func (c IntranetDomainConfig) DomainNetworks() []*net.IPNet {
	nets := make([]*net.IPNet, 0, len(c.AllowedCIDRs))
	for _, cidr := range c.AllowedCIDRs {
		if _, n, err := net.ParseCIDR(cidr); err == nil {
			nets = append(nets, n)
		}
	}
	return nets
}

var validSSLModes = map[string]bool{
	"disable":     true,
	"allow":       true,
	"prefer":      true,
	"require":     true,
	"verify-ca":   true,
	"verify-full": true,
}

// Validate checks the configuration and returns every problem found, so the
// operator can fix them all in one pass.
func (c AppConfig) Validate() error {
	var errs []error

	listeners := []struct{ name, addr string }{
		{"proxy.address", c.Proxy.Address},
		{"manager.address", c.Manager.Address},
		{"admin.address", c.Admin.Address},
	}
	seen := map[string]string{}
	for _, l := range listeners {
		if err := validateListenAddress(l.addr); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", l.name, err))
			continue
		}
		if l.name == "admin.address" {
			if err := validateLoopbackAddress(l.addr); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", l.name, err))
				continue
			}
		}
		if other, ok := seen[l.addr]; ok {
			errs = append(errs, fmt.Errorf("%s and %s both use %q", other, l.name, l.addr))
		}
		seen[l.addr] = l.name
	}

	if c.Database.Host == "" {
		errs = append(errs, errors.New("database.host is required"))
	}
	if c.Database.User == "" {
		errs = append(errs, errors.New("database.user is required"))
	}
	if c.Database.Database == "" {
		errs = append(errs, errors.New("database.database is required"))
	}
	if c.Database.Port < 1 || c.Database.Port > 65535 {
		errs = append(errs, fmt.Errorf("database.port %d is out of range (1-65535)", c.Database.Port))
	}
	if !validSSLModes[c.Database.SSLMode] {
		errs = append(errs, fmt.Errorf("database.ssl_mode %q is not valid (use disable, allow, prefer, require, verify-ca or verify-full)", c.Database.SSLMode))
	}

	if err := validateNatsURL(c.Nats.URL); err != nil {
		errs = append(errs, fmt.Errorf("nats.url: %w", err))
	}
	errs = append(errs, c.Nats.validateAuth(c.Cluster != nil)...)

	if c.Cluster != nil {
		if c.Cluster.AdvertiseAddress == "" {
			errs = append(errs, errors.New("cluster.advertise_address is required when cluster is set"))
		} else if _, port, err := net.SplitHostPort(c.Cluster.AdvertiseAddress); err != nil || port == "" {
			errs = append(errs, fmt.Errorf("cluster.advertise_address %q must be host:port", c.Cluster.AdvertiseAddress))
		}
		if err := validateNatsURL(c.Nats.URL); err != nil {
			errs = append(errs, errors.New("cluster needs nats.url: servers find each other through NATS"))
		}
	}

	if c.IntranetPorts != nil {
		errs = append(errs, c.IntranetPorts.validate(seen)...)
	}

	// TLS is mandatory: the tunnel never carries plain-text traffic. If the
	// files do not exist yet, they are generated on startup (see Prepare).
	if c.TLS.CertificatePath == "" {
		errs = append(errs, errors.New("tls.certificate_path is required"))
	}
	if c.TLS.KeyPath == "" {
		errs = append(errs, errors.New("tls.key_path is required"))
	}

	errs = append(errs, c.Limits.validate()...)
	if err := c.Logging.validate(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// validateLoopbackAddress refuses an admin address that other machines can reach. The admin API
// is protected by its login only, so it stays on the loopback interface; the panel is reached
// from the server itself.
func validateLoopbackAddress(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%q must be on the loopback interface (127.0.0.1 or ::1): the admin API is not meant to be reachable from other machines", addr)
	}
	return nil
}

func validateListenAddress(addr string) error {
	if addr == "" {
		return errors.New("is empty")
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%q is not a host:port address (use \":5050\" to listen on all interfaces)", addr)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("port %q is not in range 1-65535", port)
	}
	return nil
}

// validateAuth checks the NATS credentials. Credentials never go over a plain
// connection. A cluster must authenticate, because its presence messages decide
// where visitors are relayed.
func (n NatsConfig) validateAuth(cluster bool) []error {
	var errs []error
	hasUser := n.Username != "" || n.Password != ""
	hasToken := n.Token != ""
	if hasUser && hasToken {
		errs = append(errs, errors.New("nats: use username and password, or token, not both"))
	}
	if hasUser && (n.Username == "" || n.Password == "") {
		errs = append(errs, errors.New("nats: username and password must be set together"))
	}
	authenticated := hasUser || hasToken
	secure := strings.HasPrefix(n.URL, "tls://")
	if authenticated && !secure {
		errs = append(errs, errors.New("nats.url must start with tls:// when nats credentials are set"))
	}
	if cluster {
		if !authenticated {
			errs = append(errs, errors.New("a cluster needs nats credentials: set nats.username and nats.password, or nats.token"))
		}
		if !secure {
			errs = append(errs, errors.New("a cluster needs a tls:// nats.url"))
		}
	}
	return errs
}

func validateNatsURL(raw string) error {
	if raw == "" {
		return errors.New("is required because clients are dispatched through NATS")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%q is not a valid URL: %w", raw, err)
	}
	if u.Scheme != "nats" && u.Scheme != "tls" {
		return fmt.Errorf("%q must start with nats:// or tls://", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("%q has no host", raw)
	}
	return nil
}

var (
	loadOnce  sync.Once
	appConfig AppConfig
	loadErr   error
)

// GetConfig loads and validates the configuration once. Later calls return the
// same result, so callers can check the error instead of the process exiting.
func GetConfig() (AppConfig, error) {
	loadOnce.Do(func() {
		appConfig, loadErr = loadConfig()
	})
	return appConfig, loadErr
}

// CheckOnly is set by -check: validate the configuration, then exit.
var checkOnly bool

// CheckOnly reports whether -check was given.
func CheckOnly() bool { return checkOnly }

func loadConfig() (AppConfig, error) {
	var configPath string
	var adminAddress, managerAddress, proxyAddress, tlsCert, tlsKey string
	var redisHost, redisPassword string
	var redisPort, redisDatabase, redisPoolSize, redisMinIdleConns, redisPoolTimeout int
	var dbHost, dbUser, dbPassword, dbName, dbSSLMode string
	var dbPort int
	var natsURL string

	defaultConfig := AppConfig{
		Limits:  LimitsConfig(limits.Defaults()),
		Logging: LoggingConfig{Format: "text"},
		Admin: AdminConfig{
			// Loopback only: the admin API should not be reachable from the network.
			Address: "127.0.0.1:5052",
		},
		Manager: ManagerConfig{
			Address: ":5051",
		},
		Proxy: ProxyConfig{
			Address: ":5050",
		},
		Redis: RedisConfig{
			Host:         "localhost",
			Port:         6379,
			Database:     0,
			PoolSize:     10,
			MinIdleConns: 3,
			PoolTimeout:  30,
		},
		Database: DatabaseConfig{
			Host:     "localhost",
			Port:     5432,
			User:     "postgres",
			Password: "",
			Database: "app_db",
			SSLMode:  "disable",
		},
		Nats: NatsConfig{
			URL: "nats://localhost:4222",
		},
		TLS: TLSConfig{
			// Relative paths are resolved against the directory of the
			// configuration file.
			CertificatePath: "certs/server.crt",
			KeyPath:         "certs/server.key",
		},
	}

	flag.StringVar(&configPath, "c", "/etc/lipstick/config.yml", "Path to the configuration file")
	flag.BoolVar(&checkOnly, "check", false, "Validate the configuration and exit, without starting anything")
	flag.StringVar(&adminAddress, "admin-addr", "", "Address for the admin API (overrides admin.address)")
	flag.StringVar(&managerAddress, "manager-addr", "", "Address for tunnel client connections (overrides manager.address)")
	flag.StringVar(&proxyAddress, "proxy-addr", "", "Address for visitors (overrides proxy.address)")
	flag.StringVar(&tlsCert, "tls-cert", "", "Path to the TLS certificate (overrides tls.certificate_path)")
	flag.StringVar(&tlsKey, "tls-key", "", "Path to the TLS key (overrides tls.key_path)")
	flag.StringVar(&redisHost, "redis-host", "", "Redis host (overrides redis.host)")
	flag.IntVar(&redisPort, "redis-port", 0, "Redis port (overrides redis.port)")
	flag.StringVar(&redisPassword, "redis-password", "", "Redis password (overrides redis.password)")
	flag.IntVar(&redisDatabase, "redis-db", 0, "Redis database index (overrides redis.database)")
	flag.IntVar(&redisPoolSize, "redis-pool-size", 0, "Redis pool size (overrides redis.pool_size)")
	flag.IntVar(&redisMinIdleConns, "redis-min-idle-conns", 0, "Redis minimum idle connections (overrides redis.min_idle_conns)")
	flag.IntVar(&redisPoolTimeout, "redis-pool-timeout", 0, "Redis pool timeout in seconds (overrides redis.pool_timeout)")
	flag.StringVar(&dbHost, "db-host", "", "Database host (overrides database.host)")
	flag.IntVar(&dbPort, "db-port", 0, "Database port (overrides database.port)")
	flag.StringVar(&dbUser, "db-user", "", "Database user (overrides database.user)")
	flag.StringVar(&dbPassword, "db-password", "", "Database password (overrides database.password)")
	flag.StringVar(&dbName, "db-name", "", "Database name (overrides database.database)")
	flag.StringVar(&dbSSLMode, "db-ssl-mode", "", "Database SSL mode (overrides database.ssl_mode)")
	flag.StringVar(&natsURL, "nats-url", "", "NATS URL (overrides nats.url)")

	flag.Parse()

	// Only flags the user actually wrote override the file. A flag left at its
	// zero value, such as -redis-db 0, still counts when it is written.
	set := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })

	overrides := func(cfg *AppConfig) {
		if set["admin-addr"] {
			cfg.Admin.Address = adminAddress
		}
		if set["manager-addr"] {
			cfg.Manager.Address = managerAddress
		}
		if set["proxy-addr"] {
			cfg.Proxy.Address = proxyAddress
		}
		if set["tls-cert"] {
			cfg.TLS.CertificatePath = tlsCert
		}
		if set["tls-key"] {
			cfg.TLS.KeyPath = tlsKey
		}
		if set["redis-host"] {
			cfg.Redis.Host = redisHost
		}
		if set["redis-port"] {
			cfg.Redis.Port = redisPort
		}
		if set["redis-password"] {
			cfg.Redis.Password = redisPassword
		}
		if set["redis-db"] {
			cfg.Redis.Database = redisDatabase
		}
		if set["redis-pool-size"] {
			cfg.Redis.PoolSize = redisPoolSize
		}
		if set["redis-min-idle-conns"] {
			cfg.Redis.MinIdleConns = redisMinIdleConns
		}
		if set["redis-pool-timeout"] {
			cfg.Redis.PoolTimeout = redisPoolTimeout
		}
		if set["db-host"] {
			cfg.Database.Host = dbHost
		}
		if set["db-port"] {
			cfg.Database.Port = dbPort
		}
		if set["db-user"] {
			cfg.Database.User = dbUser
		}
		if set["db-password"] {
			cfg.Database.Password = dbPassword
		}
		if set["db-name"] {
			cfg.Database.Database = dbName
		}
		if set["db-ssl-mode"] {
			cfg.Database.SSLMode = dbSSLMode
		}
		if set["nats-url"] {
			cfg.Nats.URL = natsURL
		}
	}

	return loadConfigWith(configPath, defaultConfig, overrides)
}

// loadConfigFrom reads the YAML file over the given defaults, then validates
// the result. Used by tests and by loadConfig.
func loadConfigFrom(configPath string, defaultConfig AppConfig) (AppConfig, error) {
	return loadConfigWith(configPath, defaultConfig, nil)
}

// loadConfigWith applies the file, then the command-line overrides, then
// validates. Relative TLS paths from the file are resolved against the file's
// directory. Paths given on the command line are used as written, relative to
// the working directory, as usual for flags.
func loadConfigWith(configPath string, defaultConfig AppConfig, overrides func(*AppConfig)) (AppConfig, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return AppConfig{}, fmt.Errorf("cannot read configuration file %q: %w (use -c to point to another file)", configPath, err)
	}

	// KnownFields makes misspelled or unsupported keys an error instead of
	// being silently ignored.
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&defaultConfig); err != nil && !errors.Is(err, io.EOF) {
		return AppConfig{}, fmt.Errorf("invalid configuration file %q: %w", configPath, err)
	}

	baseDir := filepath.Dir(configPath)
	defaultConfig.TLS.CertificatePath = resolvePath(baseDir, defaultConfig.TLS.CertificatePath)
	defaultConfig.TLS.KeyPath = resolvePath(baseDir, defaultConfig.TLS.KeyPath)

	if overrides != nil {
		overrides(&defaultConfig)
	}

	if err := defaultConfig.Validate(); err != nil {
		return AppConfig{}, fmt.Errorf("invalid configuration (file %q and command-line flags):\n%w", configPath, err)
	}

	return defaultConfig, nil
}

func resolvePath(baseDir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(baseDir, p)
}

func (p *IntranetPortsConfig) validate(seen map[string]string) []error {
	var errs []error

	ip := net.ParseIP(p.BindAddress)
	switch {
	case ip == nil:
		errs = append(errs, fmt.Errorf("intranet_ports.bind_address %q is not an IP address", p.BindAddress))
	case ip.IsUnspecified():
		errs = append(errs, errors.New("intranet_ports.bind_address must be one intranet interface, not 0.0.0.0 or ::"))
	}

	if len(p.PortRange) != 2 {
		errs = append(errs, errors.New("intranet_ports.port_range must be [min, max]"))
	} else {
		min, max := p.PortRange[0], p.PortRange[1]
		if min < 1 || max > 65535 || min > max {
			errs = append(errs, fmt.Errorf("intranet_ports.port_range [%d, %d] is not a valid range of ports", min, max))
		}
		// seen maps each listener address (host:port) to its config name. A port
		// range must not cover a listener the server already uses.
		for listenAddr, configName := range seen {
			_, port, err := net.SplitHostPort(listenAddr)
			if err != nil {
				continue
			}
			if n, err := strconv.Atoi(port); err == nil && n >= min && n <= max {
				errs = append(errs, fmt.Errorf("intranet_ports.port_range overlaps %s (%s)", configName, listenAddr))
			}
		}
	}

	if len(p.Domains) == 0 {
		errs = append(errs, errors.New("intranet_ports.domains is empty: no domain may reserve a port"))
	}
	names := map[string]bool{}
	for i, d := range p.Domains {
		label := fmt.Sprintf("intranet_ports.domains[%d]", i)
		if d.Name == "" || strings.Contains(d.Name, ":") || strings.Contains(d.Name, "/") {
			errs = append(errs, fmt.Errorf("%s.name must be a bare host name", label))
		} else if names[d.Name] {
			errs = append(errs, fmt.Errorf("%s.name %q is listed twice", label, d.Name))
		}
		names[d.Name] = true
		if len(d.AllowedCIDRs) == 0 {
			errs = append(errs, fmt.Errorf("%s.allowed_cidrs is required: a domain with no networks cannot use its port", label))
		}
		for _, cidr := range d.AllowedCIDRs {
			_, n, err := net.ParseCIDR(cidr)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s.allowed_cidrs: %q is not a CIDR range", label, cidr))
				continue
			}
			if ones, _ := n.Mask.Size(); ones == 0 {
				errs = append(errs, fmt.Errorf("%s.allowed_cidrs: %q allows the whole internet; list the intranet ranges", label, cidr))
			}
		}
	}
	return errs
}

// LimitsConfig is the "limits" section. Each value is a rate or a count; 0 disables it.
type LimitsConfig struct {
	VisitorIPRate  float64 `yaml:"visitor_ip_rate"`
	VisitorIPBurst int     `yaml:"visitor_ip_burst"`
	DomainRate     float64 `yaml:"domain_rate"`
	DomainBurst    int     `yaml:"domain_burst"`
	ConnsPerIP     int     `yaml:"connections_per_ip"`
	ConnsPerDomain int     `yaml:"connections_per_domain"`
	AdminIPRate    float64 `yaml:"admin_ip_rate"`
	AdminIPBurst   int     `yaml:"admin_ip_burst"`
	// DomainBandwidth is bytes per second for a domain that sets none; 0 is unlimited.
	DomainBandwidth int64 `yaml:"domain_bandwidth_bytes_per_second"`
	// DomainMonthlyQuota is bytes per calendar month for a domain that sets none; 0 is unlimited.
	DomainMonthlyQuota int64 `yaml:"domain_monthly_quota_bytes"`
	// VisitorIdleSeconds closes a visitor connection idle in both directions for this long, unless
	// a request is waiting for its reply. 0 is the default (600); a negative value turns it off.
	VisitorIdleSeconds int `yaml:"visitor_idle_seconds"`
}

// validateLimits refuses values that cannot mean anything, such as a negative rate, or
// a rate with no burst to allow the first request.
func (l LimitsConfig) validate() []error {
	var errs []error
	if l.VisitorIPRate < 0 || l.DomainRate < 0 || l.AdminIPRate < 0 {
		errs = append(errs, errors.New("limits: rates cannot be negative"))
	}
	if l.DomainBandwidth < 0 || l.DomainMonthlyQuota < 0 {
		errs = append(errs, errors.New("limits: bandwidth and quotas cannot be negative"))
	}
	if l.ConnsPerIP < 0 || l.ConnsPerDomain < 0 {
		errs = append(errs, errors.New("limits: connection limits cannot be negative"))
	}
	if (l.VisitorIPRate > 0 && l.VisitorIPBurst < 1) || (l.DomainRate > 0 && l.DomainBurst < 1) || (l.AdminIPRate > 0 && l.AdminIPBurst < 1) {
		errs = append(errs, errors.New("limits: a rate needs a burst of at least 1"))
	}
	return errs
}

// LoggingConfig is the "logging" section. Format is "text" (default, for a terminal) or
// "json" (one object per line, for a log collector).
type LoggingConfig struct {
	Format string `yaml:"format"`
}

func (l LoggingConfig) validate() error {
	switch l.Format {
	case "", "text", "json": // empty means text
		return nil
	}
	return fmt.Errorf("logging.format must be text or json, not %q", l.Format)
}
