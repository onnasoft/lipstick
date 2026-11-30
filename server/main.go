package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"time"

	"net/http"
	_ "net/http/pprof"

	"github.com/OnnaSoft/lipstick/helper"
	"github.com/OnnaSoft/lipstick/logger"
	"github.com/OnnaSoft/lipstick/server/admin"
	"github.com/OnnaSoft/lipstick/server/audit"
	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/OnnaSoft/lipstick/server/config"
	"github.com/OnnaSoft/lipstick/server/db"
	"github.com/OnnaSoft/lipstick/server/limits"
	"github.com/OnnaSoft/lipstick/server/manager"
)

// shutdownTimeout is how long a stopping server waits for the visits in progress.
const shutdownTimeout = 30 * time.Second

// version is the release the binary is built from. The release build sets it with
// -ldflags "-X main.version=<tag>"; a local build keeps "dev".
var version = "dev"

func main() {
	started := time.Now()
	conf, err := config.GetConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error de configuración:")
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if err := logger.Default.SetFormat(conf.Logging.Format); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// Debug mode comes from the configuration (debug: true), before anything opens a connection.
	logger.Default.SetDebug(conf.Debug)
	db.SetDebug(conf.Debug)
	if conf.Debug {
		// pprof answers in plain HTTP and shows the process memory, so it is bound to loopback only.
		go func() {
			log.Println("Iniciando servidor pprof en 127.0.0.1:6060 (solo loopback, HTTP sin TLS)")
			log.Println(http.ListenAndServe("127.0.0.1:6060", nil))
		}()
	}

	if conf.AdminSecretKey != "" {
		log.Println("note: admin_secret_key is no longer used. It only protected the admin API, which now uses accounts (lipstick-server admin create). Tunnel clients are not affected: they authenticate with the key of their domain. You can delete the line from config.yml.")
	}

	if config.CheckOnly() {
		fmt.Println("configuración válida")
		os.Exit(0)
	}

	// The file that holds the key of the stored client keys and visitor secrets. It is loaded
	// once the database is open, see auth.LoadSecretKey.
	keyFile := conf.Secrets.KeyFile
	if keyFile == "" {
		keyFile = "secret.key"
	}

	// Console command for domains: creates a domain with a new key and prints the key once.
	// It runs here, on the server machine, and never opens a network port.
	if flag.NArg() > 0 && flag.Arg(0) == "domain" {
		db.Migrate(conf.Database)
		conn, err := db.GetConnection(conf.Database)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error de base de datos:", err)
			os.Exit(1)
		}
		if _, err := auth.LoadSecretKey(conn, keyFile, conf.Cluster != nil); err != nil {
			fmt.Fprintln(os.Stderr, "Error de la clave de cifrado:", err)
			os.Exit(1)
		}
		os.Exit(admin.RunDomainConsole(auth.NewAuthManagerWithDB(conn), flag.Args()[1:], os.Stdout, os.Stderr,
			admin.ConnectInfo{TunnelHost: conf.Proxy.TunnelHost, Port: publicPort(conf.Proxy.Address)}, version))
	}

	// Console commands for admin accounts. They run here, on the server machine,
	// and never open a network port.
	// flag.Args holds what is left after the flags, so "-c file admin create ..." works.
	if flag.NArg() > 0 && flag.Arg(0) == "admin" {
		db.Migrate(conf.Database)
		conn, err := db.GetConnection(conf.Database)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error de base de datos:", err)
			os.Exit(1)
		}
		os.Exit(admin.RunConsole(auth.NewAdminStore(conn), flag.Args()[1:], admin.ReadTerminalPassword, os.Stdout, os.Stderr))
	}

	// A cluster server never generates its certificate: it must be the one the others trust.
	prepareTLS := conf.TLS.Prepare
	if conf.Cluster != nil {
		prepareTLS = conf.TLS.PrepareExisting
	}
	tlsConfig, err := prepareTLS()
	if err == nil {
		watchCertificateExpiry(tlsConfig)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error de TLS:", err)
		os.Exit(1)
	}

	rawProxy, err := net.Listen("tcp", conf.Proxy.Address)
	if err != nil {
		fmt.Fprintf(os.Stderr, "No se puede escuchar el proxy en %s: %v (revisa proxy.address)\n", conf.Proxy.Address, err)
		os.Exit(1)
	}
	sniProxy := helper.NewSNIListener(rawProxy, tlsConfig)
	proxy := helper.NewListenerManager(sniProxy)
	var dtlsProxy net.PacketConn
	if conf.Proxy.UDP {
		dtlsProxy, err = net.ListenPacket("udp", conf.Proxy.Address)
		if err != nil {
			fmt.Fprintf(os.Stderr, "No se puede escuchar DTLS en %s: %v (revisa proxy.address)\n", conf.Proxy.Address, err)
			os.Exit(1)
		}
	}

	var listening, draining atomic.Bool
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)

	db.Migrate(conf.Database)
	conn, err := db.GetConnection(conf.Database)
	if err != nil {
		log.Fatal(err)
	}

	// The key must be in place before anything reads a stored key or secret.
	created, err := auth.LoadSecretKey(conn, keyFile, conf.Cluster != nil)
	if err != nil {
		log.Fatalf("secrets: %v", err)
	}
	if created {
		log.Printf("WARNING: created the encryption key %s. Back it up with the database: without it the stored client keys and visitor secrets cannot be read.", keyFile)
	}

	// The presence bus is NATS. It is opened before the manager variable shadows the package.
	var presenceBus manager.PresenceBus
	if conf.Cluster != nil {
		presenceBus, err = manager.NatsBus()
		if err != nil {
			log.Fatalf("cluster: %v", err)
		}
	}
	requestStore := manager.NewGormRequestStore(conn)
	// Read before the variable named manager shadows the package.
	clusterStatus := func() ([]manager.DomainStats, error) { return manager.ReadClusterStatus(conn, time.Now()) }
	manager := manager.SetupManager(tlsConfig)
	manager.SetTunnelHost(conf.Proxy.TunnelHost)
	sniProxy.SetRoute(manager.RoutePassthrough)
	manager.StartRequestPersistence(requestStore)
	if conf.Cluster != nil {
		if err := manager.StartCluster(*conf.Cluster, tlsConfig, presenceBus); err != nil {
			log.Fatalf("cluster: %v", err)
		}
	}
	admin := admin.SetupAdmin(conf.Admin.Address, auth.MakeAdminStore(), tlsConfig)
	admin.SetDomainChangedHook(manager.DomainChanged)
	// A server that fails a dependency check (database, NATS) or is shutting down says so in its
	// presence, and the others send it visits only when no ready server holds the domain.
	manager.SetHealth(func() bool { return len(admin.Unready()) == 0 })
	admin.SetServerInfo(version, started)
	admin.SetConnectInfo(conf.Proxy.TunnelHost, publicPort(conf.Proxy.Address))
	// The state of every server goes to the database, and the admin reads it back from
	// there, so any server of a cluster answers with the same numbers.
	hostname, _ := os.Hostname()
	nodeName := hostname + "/" + conf.Proxy.Address
	manager.StartNodeStatus(conn, nodeName)
	if conf.Cluster != nil {
		admin.SetClusterClients(manager.ClusterClients, nodeName)
	}
	admin.SetStatsSource(clusterStatus)
	admin.SetClientControl(manager)
	admin.SetQuotaSource(manager)
	admin.SetLimitsSource(manager)
	admin.SetRequestSource(manager.RecentRequests)
	// Every change is recorded before it is made; without this, changes are refused.
	admin.SetAudit(audit.NewStore(conn))
	admin.SetMetricsSource(manager.Metrics)
	// Visitor limits (per address and per domain, connections) and the admin request limit.
	limitSettings := limits.Settings(conf.Limits)
	manager.ConfigureLimits(limitSettings)
	manager.SetQuotaStore(conn)
	manager.SetSharedNonceStore(conn)
	admin.SetRateLimit(limits.AdminLimiter(limitSettings, nil))
	checks := map[string]func() error{
		"database": func() error {
			sqlDB, err := conn.DB()
			if err != nil {
				return err
			}
			return sqlDB.Ping()
		},
	}
	if presenceBus != nil {
		checks["nats"] = func() error {
			if b, ok := presenceBus.(interface{ Connected() bool }); ok && b.Connected() {
				return nil
			}
			return errors.New("NATS is not connected")
		}
	}
	admin.SetHealthChecks(checks)

	if conf.IntranetPorts != nil {
		policy := make(map[string][]*net.IPNet, len(conf.IntranetPorts.Domains))
		for _, d := range conf.IntranetPorts.Domains {
			policy[d.Name] = d.DomainNetworks()
		}
		manager.ConfigureIntranetPorts(conf.IntranetPorts.BindAddress, conf.IntranetPorts.PortRange[0], conf.IntranetPorts.PortRange[1], policy)
		logger.Default.Info("Intranet ports enabled on", conf.IntranetPorts.BindAddress, "range", conf.IntranetPorts.PortRange)
	}

	proxy.OnListen(func() {
		listening.Store(true)
		logger.Default.Info("Listening proxy on ", conf.Proxy.Address)
	})
	// Readiness: not ready until the proxy listens, and not once shutdown has begun.
	admin.SetReadiness(func() []string {
		var reasons []string
		if !listening.Load() {
			reasons = append(reasons, "not_listening")
		}
		if draining.Load() {
			reasons = append(reasons, "draining")
		}
		return reasons
	})
	proxy.OnClose(func() { logger.Default.Info("Proxy closed") })
	proxy.OnTCPConn(func(c net.Conn) {
		go manager.HandleTCPConn(c)
	})
	proxy.OnHTTPConn(func(c net.Conn, req *http.Request) {
		go manager.HandleHTTPConn(c, req)
	})

	go admin.Listen()
	go proxy.ListenAndServe()
	if dtlsProxy != nil {
		_, portText, _ := net.SplitHostPort(conf.Proxy.Address)
		dtlsPort, _ := strconv.Atoi(portText)
		go manager.ServeDTLSProxy(dtlsProxy, tlsConfig, dtlsPort)
		logger.Default.Info("Listening DTLS proxy on", conf.Proxy.Address)
	}
	<-interrupt
	draining.Store(true)
	fmt.Println("Desconectando...")
	// Stop taking new visits and tunnel clients, let the visits in progress finish (up to
	// shutdownTimeout), then close everything that is left.
	proxy.Close()
	if dtlsProxy != nil {
		dtlsProxy.Close()
	}
	if open := manager.Drain(shutdownTimeout); open > 0 {
		logger.Default.Info("Shutdown: closing", open, "visitor connections that did not finish in", shutdownTimeout)
	}
	manager.Close()
}

// watchCertificateExpiry exports the certificate's expiry and warns in the log while it is near,
// and after it has passed. The certificate is not reloaded: a renewal needs a restart.
func watchCertificateExpiry(tlsConfig *tls.Config) {
	notAfter, err := config.CertificateNotAfter(tlsConfig)
	if err != nil {
		logger.Default.Error("cannot read the certificate expiry:", err)
		return
	}
	manager.SetCertificateExpiry(notAfter)
	check := func() {
		left := time.Until(notAfter)
		switch {
		case left <= 0:
			logger.Default.Error("the TLS certificate expired at", notAfter.Format(time.RFC3339), "- clients cannot verify this server until it is replaced and restarted")
		case left < config.ExpiryWarningWindow:
			logger.Default.Warning("the TLS certificate expires at", notAfter.Format(time.RFC3339), "- renew it and restart the server")
		}
	}
	check()
	go func() {
		for range time.Tick(12 * time.Hour) {
			check()
		}
	}()
}

// publicPort is the port of a listen address such as ":5050". It is 5050 when the address has none.
func publicPort(address string) int {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return 5050
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return 5050
	}
	return n
}
