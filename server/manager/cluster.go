package manager

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/OnnaSoft/lipstick/helper"
	"github.com/OnnaSoft/lipstick/logger"
	"github.com/OnnaSoft/lipstick/server/config"
	"github.com/OnnaSoft/lipstick/server/subscriptions"
	"github.com/hashicorp/yamux"
	"github.com/nats-io/nats.go"
)

// Cluster routing. Servers that share a database, NATS and a certificate can serve
// the same domains. Each server publishes, on NATS, the domains it holds tunnel
// sessions for. A visitor that reaches a server with no session for its domain is
// relayed to a server that has one. The relay is a TLS connection to that server's
// manager port, authenticated with a proof made with the domain key.
var presenceEvery = 5 * time.Second // a variable so the tests can run it faster

const (
	presenceSubject  = "lipstick.presence"
	domainSubject    = "lipstick.domain.changed"
	presenceTTL      = 15 * time.Second
	relayDialTimeout = 5 * time.Second
	relayWriteWait   = 5 * time.Second
)

// presenceMsg says that server holds a number of sessions for domain.
type presenceMsg struct {
	Server   string `json:"server"`
	Domain   string `json:"domain"`
	Sessions int    `json:"sessions"`
	// Unready is set by a server whose health check fails. A server that does not say it is
	// unready, including an older one, is taken as ready.
	Unready bool `json:"unready,omitempty"`
}

// cluster is the state of this server in its cluster.
type cluster struct {
	advertise  string      // host:port of this server's proxy port, as the others reach it
	tunnelHost string      // the tunnel host: the name peers verify and send in SNI
	tls        *tls.Config // trust for dialing the other servers

	mu    sync.Mutex
	peers map[string]map[string]peerState // domain -> server -> last presence
	// turns counts the visits per domain, so each visit starts with the next holder. See candidatesFor.
	turns sync.Map // domain -> *atomic.Uint64

	relayMu sync.Mutex
	relays  map[string]*relaySession // peer|domain -> session
}

// observe records a presence message. Messages from this server are ignored, and a
// server that reports no sessions is forgotten.
func (c *cluster) observe(m presenceMsg, now time.Time) {
	if m.Server == "" || m.Domain == "" || m.Server == c.advertise {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if m.Sessions <= 0 {
		delete(c.peers[m.Domain], m.Server)
		return
	}
	if c.peers[m.Domain] == nil {
		c.peers[m.Domain] = make(map[string]peerState)
	}
	c.peers[m.Domain][m.Server] = peerState{seen: now, unready: m.Unready}
}

// peerFor returns the other server that most recently reported sessions for
// domain. Entries not renewed within presenceTTL are dropped.
func (c *cluster) peerFor(domain string, now time.Time) (string, bool) {
	peers := c.peersFor(domain, now)
	if len(peers) == 0 {
		return "", false
	}
	return peers[0], true
}

// peerState is what a peer last said about a domain.
type peerState struct {
	seen    time.Time
	unready bool
}

// freshPeers returns the servers that recently reported a session for domain, freshest first, split
// into the ready ones and the unready ones. Each list keeps the freshest-first order.
func (c *cluster) freshPeers(domain string, now time.Time) (ready, unready []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	type seenPeer struct {
		server string
		state  peerState
	}
	var fresh []seenPeer
	for server, st := range c.peers[domain] {
		if now.Sub(st.seen) > presenceTTL {
			delete(c.peers[domain], server)
			continue
		}
		fresh = append(fresh, seenPeer{server, st})
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].state.seen.After(fresh[j].state.seen) })
	for _, p := range fresh {
		if p.state.unready {
			unready = append(unready, p.server)
		} else {
			ready = append(ready, p.server)
		}
	}
	return ready, unready
}

// peersFor returns every server that recently reported a session for domain, ready ones first and
// then unready ones, each freshest first. A visit tries them in this order.
func (c *cluster) peersFor(domain string, now time.Time) []string {
	ready, unready := c.freshPeers(domain, now)
	return append(ready, unready...)
}

// candidatesFor returns the holders of domain in the order a visit tries them. The ready holders
// come first, and each visit starts one ready holder further on, so visits are shared across them in
// turn; the rest of the order (for failover) follows the start. The unready holders come last.
func (c *cluster) candidatesFor(domain string, now time.Time) []string {
	ready, unready := c.freshPeers(domain, now)
	if len(ready) > 1 {
		v, _ := c.turns.LoadOrStore(domain, &atomic.Uint64{})
		start := int((v.(*atomic.Uint64).Add(1) - 1) % uint64(len(ready)))
		rotated := make([]string, 0, len(ready))
		rotated = append(rotated, ready[start:]...)
		rotated = append(rotated, ready[:start]...)
		ready = rotated
	}
	// The unready ones come last: a visit still tries them when no ready server can take it.
	return append(ready, unready...)
}

// PresenceBus carries presence messages between the servers of a cluster. NATS
// implements it in production (see NatsBus). The tests use an in-memory bus.
type PresenceBus interface {
	Publish(topic string, data []byte) error
	SubscribeBroadcast(topic string, cb func(data []byte)) error
}

// natsBus adapts the shared NATS connection to PresenceBus.
type natsBus struct {
	mgr *subscriptions.SubscriptionManager
}

func (b natsBus) Publish(topic string, data []byte) error { return b.mgr.Publish(topic, data) }

// Connected reports whether the bus is reachable right now. It is used by /health.
func (b natsBus) Connected() bool { return b.mgr.Connected() }

func (b natsBus) SubscribeBroadcast(topic string, cb func(data []byte)) error {
	_, err := b.mgr.SubscribeBroadcast(topic, func(msg *nats.Msg) { cb(msg.Data) })
	return err
}

// NatsBus returns the presence bus on the shared NATS connection.
func NatsBus() (PresenceBus, error) {
	mgr, err := subscriptions.GetSubscriptionManager()
	if err != nil {
		return nil, fmt.Errorf("cluster needs NATS: %w", err)
	}
	return natsBus{mgr: mgr}, nil
}

// StartCluster joins the cluster over bus. The certificate of this server is trusted
// for the other servers unless cluster.ca_file names their CA.
func (manager *Manager) StartCluster(conf config.ClusterConfig, tlsConfig *tls.Config, bus PresenceBus) error {
	roots, err := clusterRoots(conf.CAFile, tlsConfig)
	if err != nil {
		return err
	}
	c := &cluster{
		advertise:  conf.AdvertiseAddress,
		tunnelHost: manager.tunnelHost,
		tls:        &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		peers:      make(map[string]map[string]peerState),
		relays:     make(map[string]*relaySession),
	}
	if err := bus.SubscribeBroadcast(presenceSubject, func(data []byte) {
		var m presenceMsg
		if err := json.Unmarshal(data, &m); err == nil {
			c.observe(m, time.Now())
		}
	}); err != nil {
		return fmt.Errorf("cluster cannot subscribe to presence: %w", err)
	}
	advertise := conf.AdvertiseAddress
	if err := bus.SubscribeBroadcast(domainSubject, func(data []byte) {
		var msg domainMsg
		if err := json.Unmarshal(data, &msg); err != nil || msg.Domain == "" || msg.Server == advertise {
			return // this server already acted on its own change
		}
		manager.forgetDomain(msg.Domain)
	}); err != nil {
		return fmt.Errorf("cluster cannot subscribe to domain changes: %w", err)
	}
	manager.cluster = c
	manager.presenceBus = bus
	go manager.publishPresence(bus)
	logger.Default.Info("Cluster joined as", conf.AdvertiseAddress)
	return nil
}

// clusterRoots returns the certificates trusted for the other servers.
func clusterRoots(caFile string, tlsConfig *tls.Config) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("cannot read cluster CA %q: %w", caFile, err)
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("cluster CA %q has no PEM certificates", caFile)
		}
		return pool, nil
	}
	if tlsConfig == nil || len(tlsConfig.Certificates) == 0 || len(tlsConfig.Certificates[0].Certificate) == 0 {
		return nil, fmt.Errorf("cluster needs a certificate or cluster.ca_file")
	}
	leaf, err := x509.ParseCertificate(tlsConfig.Certificates[0].Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("cannot read this server's certificate: %w", err)
	}
	pool.AddCert(leaf)
	return pool, nil
}

// publishPresence announces, every presenceEvery, the domains with sessions here.
func (manager *Manager) publishPresence(bus PresenceBus) {
	ticker := time.NewTicker(presenceEvery)
	defer ticker.Stop()
	for range ticker.C {
		manager.hubs.Range(func(key, value any) bool {
			hub := value.(*NetworkHub)
			n := hub.muxCount()
			if n == 0 {
				return true
			}
			data, err := json.Marshal(presenceMsg{Server: manager.cluster.advertise, Domain: key.(string), Sessions: n, Unready: !manager.healthy()})
			if err == nil {
				err = bus.Publish(presenceSubject, data)
			}
			if err != nil {
				logger.Default.Error("Cannot publish presence:", err)
			}
			return true
		})
	}
}

// relaySession is a persistent session from this server to one peer, for one
// domain. The peer accepts streams on it; each stream is one visitor.
type relaySession struct {
	session *yamux.Session
	carrier net.Conn
}

// relayTimeout bounds the header line and the first write on a relayed stream.
const relayTimeout = 5 * time.Second

// routeVisitor relays a visitor to another server of the cluster. It does not block:
// the relay runs in its own goroutine, so the hub loop is never held. Without a
// server that has a session for the domain, the visitor gets 502.
func (manager *Manager) routeVisitor(domain string, visitor *helper.RemoteConn, port int) {
	go manager.relayVisitor(domain, visitor, port)
}

func (manager *Manager) relayVisitor(domain string, visitor *helper.RemoteConn, port int) {
	c := manager.cluster
	if c == nil {
		rejectVisitor(visitor)
		return
	}
	peers := c.candidatesFor(domain, time.Now())
	if len(peers) == 0 {
		logger.Default.Error("No server of the cluster has a tunnel for domain:", domain)
		rejectVisitor(visitor)
		return
	}
	// The key is read only when a session must be opened, not for every visitor.
	apiKey := func() (string, error) {
		record, err := manager.authManager.GetDomain(domain)
		if err != nil {
			return "", err
		}
		return record.ApiKey, nil
	}
	// Failover: the freshest holder first; if it cannot take the visit, the next one. The visitor
	// has received nothing until a holder accepts it, so the next attempt is safe.
	for _, peer := range peers {
		if manager.relayThrough(c, peer, domain, apiKey, visitor, port) {
			return
		}
		logger.Default.Error("Relay to", peer, "for domain", domain, "failed; trying the next server of the cluster")
	}
	rejectVisitor(visitor)
}

// relayThrough hands the visitor to peer and carries its traffic. It returns false, with the visitor
// untouched, when the peer cannot take it: no session, or a broken connection. Once the visitor is
// handed over it returns true, and the visit is over when this returns.
func (manager *Manager) relayThrough(c *cluster, peer, domain string, apiKey func() (string, error), visitor *helper.RemoteConn, port int) bool {
	rs, err := c.relayFor(peer, domain, apiKey)
	if err != nil {
		logger.Default.Error("Cannot relay to peer", peer, "for domain", domain, ":", err)
		return false
	}
	stream, err := rs.session.OpenStream()
	if err != nil {
		c.dropRelay(peer, domain, rs)
		return false
	}
	stream.SetWriteDeadline(time.Now().Add(relayTimeout))
	_, err = stream.Write([]byte("LIPSTICK-RELAY " + strconv.Itoa(port) + "\n"))
	stream.SetWriteDeadline(time.Time{})
	if err != nil {
		stream.Close()
		c.dropRelay(peer, domain, rs)
		return false
	}
	relayBothWays(visitor, helper.NewStreamConn(stream, rs.carrier))
	return true
}

// relayFor returns the session to peer for domain, opening it if there is none.
func (c *cluster) relayFor(peer, domain string, apiKey func() (string, error)) (*relaySession, error) {
	key := peer + "|" + domain
	c.relayMu.Lock()
	current := c.relays[key]
	c.relayMu.Unlock()
	if current != nil && !current.session.IsClosed() {
		return current, nil
	}

	k, err := apiKey()
	if err != nil {
		return nil, err
	}
	fresh, err := dialRelay(c.tls, peer, c.tunnelHost, domain, k)
	if err != nil {
		return nil, err
	}

	c.relayMu.Lock()
	defer c.relayMu.Unlock()
	if cur := c.relays[key]; cur != nil && !cur.session.IsClosed() {
		// Another visit opened one meanwhile. Keep that one.
		fresh.session.Close()
		return cur, nil
	}
	c.relays[key] = fresh
	return fresh, nil
}

// dropRelay forgets a session that failed, so the next visit opens a new one.
func (c *cluster) dropRelay(peer, domain string, rs *relaySession) {
	key := peer + "|" + domain
	c.relayMu.Lock()
	if c.relays[key] == rs {
		delete(c.relays, key)
	}
	c.relayMu.Unlock()
	rs.session.Close()
}

// dialRelay opens the authenticated relay session to a peer. The peer checks the
// proof once, when the session opens.
func dialRelay(base *tls.Config, peer, tunnelHost, domain, apiKey string) (*relaySession, error) {
	nonce, err := helper.NewMuxNonce(time.Now())
	if err != nil {
		return nil, err
	}
	// The peer's certificate is checked against the tunnel host, which every server of the
	// cluster serves, and the same name is sent in SNI so the peer routes the relay to control.
	tlsConf := base.Clone()
	tlsConf.ServerName = tunnelHost
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: relayDialTimeout}, "tcp", peer, tlsConf)
	if err != nil {
		return nil, err
	}
	request := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\n%s: %s\r\n%s: %s\r\n%s: %s\r\n\r\n",
		relayPath, tunnelHost,
		helper.DomainHeader, domain,
		helper.RelayNonceHeader, nonce,
		helper.ProofHeader, helper.RelayProof(apiKey, nonce))
	conn.SetWriteDeadline(time.Now().Add(relayWriteWait))
	if _, err := conn.Write([]byte(request)); err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetWriteDeadline(time.Time{})
	session, err := yamux.Client(conn, muxConfig())
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &relaySession{session: session, carrier: conn}, nil
}

// relayBothWays copies bytes both ways until both sides have finished.
func relayBothWays(visitor net.Conn, peer net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(peer, visitor)
		helper.CloseWrite(peer)
		done <- struct{}{}
	}()
	go func() {
		io.Copy(visitor, peer)
		helper.CloseWrite(visitor)
		done <- struct{}{}
	}()
	<-done
	<-done
	visitor.Close()
	peer.Close()
}

// handleRelay opens a relay session from a peer. It checks the proof and the nonce
// once. The peer's streams then arrive as visitors, served by serveRelayStreams.
func (manager *Manager) handleRelay(conn net.Conn, req *http.Request) {
	domainName := requestDomain(req)
	nonce := req.Header.Get(helper.RelayNonceHeader)
	now := time.Now()

	if _, ok := helper.MuxNonceTime(nonce, now); !ok {
		logger.Default.Error("Relay session with an expired or malformed nonce for domain:", domainName)
		conn.Close()
		return
	}
	record, err := manager.authManager.GetDomain(domainName)
	if err != nil || !helper.VerifyRelayProof(record.ApiKey, nonce, req.Header.Get(helper.ProofHeader)) {
		logger.Default.Error("Relay session without a valid proof for domain:", domainName)
		conn.Close()
		return
	}
	if !manager.nonces.take(nonce, now) {
		logger.Default.Error("Relay session with a replayed nonce for domain:", domainName)
		conn.Close()
		return
	}
	hub, ok := manager.GetHub(domainName)
	if !ok {
		conn.Close()
		return
	}
	session, err := yamux.Server(conn, muxConfig())
	if err != nil {
		conn.Close()
		return
	}
	go hub.serveRelayStreams(session, conn, domainName)
}

// serveRelayStreams takes the visitors a peer relays over one session.
func (hub *NetworkHub) serveRelayStreams(session *yamux.Session, carrier net.Conn, domain string) {
	defer session.Close()
	for {
		stream, err := session.AcceptStream()
		if err != nil {
			return
		}
		go hub.serveRelayStream(stream, carrier, domain)
	}
}

// serveRelayStream gives one relayed visitor to a client session of this hub. The
// first line carries the port the visitor came in on. A visitor that no session
// can take gets 502 back through the relay.
func (hub *NetworkHub) serveRelayStream(stream *yamux.Stream, carrier net.Conn, domain string) {
	stream.SetReadDeadline(time.Now().Add(relayTimeout))
	reader := bufio.NewReader(stream)
	line, err := reader.ReadString('\n')
	if err != nil {
		stream.Close()
		return
	}
	stream.SetReadDeadline(time.Time{})
	port, err := parseRelayLine(line)
	if err != nil {
		logger.Default.Error("Bad relay line:", err)
		stream.Close()
		return
	}
	pending, _ := reader.Peek(reader.Buffered())
	wrapped := helper.NewConnWithBuffer(helper.NewStreamConn(stream, carrier), append([]byte(nil), pending...))
	visitor := &helper.RemoteConn{Conn: wrapped, Domain: domain}
	if !hub.takeMux(visitor, port) {
		rejectVisitor(visitor)
	}
}

// parseRelayLine reads "LIPSTICK-RELAY <port>". The port must be a valid number.
func parseRelayLine(line string) (int, error) {
	line = strings.TrimRight(line, "\r\n")
	rest, ok := strings.CutPrefix(line, "LIPSTICK-RELAY ")
	if !ok {
		return 0, fmt.Errorf("unexpected relay line %q", line)
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 || n > 65535 {
		return 0, fmt.Errorf("invalid relay port %q", rest)
	}
	return n, nil
}

// muxCount returns how many sessions the hub holds.
func (hub *NetworkHub) muxCount() int {
	hub.muxMu.Lock()
	defer hub.muxMu.Unlock()
	return len(hub.muxes)
}

// announceLeaving tells the other servers that this one no longer serves its domains, so they stop
// routing to it at once. Without it they would keep routing for presenceTTL after a planned stop.
// A server that crashes gives no notice; the others then drop it after presenceTTL.
func (manager *Manager) announceLeaving() {
	if manager.cluster == nil || manager.presenceBus == nil {
		return
	}
	manager.hubs.Range(func(key, _ any) bool {
		data, err := json.Marshal(presenceMsg{Server: manager.cluster.advertise, Domain: key.(string), Sessions: 0})
		if err == nil {
			err = manager.presenceBus.Publish(presenceSubject, data)
		}
		if err != nil {
			logger.Default.Error("Cannot announce leaving the cluster:", err)
		}
		return true
	})
}

// domainMsg says that a domain changed on server. Every other server forgets the domain.
type domainMsg struct {
	Server string `json:"server"`
	Domain string `json:"domain"`
}

// announceDomainChange publishes a domain change to the other servers. A single server has no bus
// and nothing to announce. A failed publish is logged: the other servers then keep their clients
// until they reconnect, which is the situation before this message existed.
func (manager *Manager) announceDomainChange(domain string) {
	if manager.cluster == nil || manager.presenceBus == nil {
		return
	}
	data, err := json.Marshal(domainMsg{Server: manager.cluster.advertise, Domain: domain})
	if err == nil {
		err = manager.presenceBus.Publish(domainSubject, data)
	}
	if err != nil {
		logger.Default.Error("Cannot announce a domain change to the cluster:", err)
	}
}

// SetHealth sets the check that says whether this server is ready to take visits. It is called on
// every presence report; a server that fails it is given visits only when no ready server holds the
// domain. Without a check the server is taken as ready.
func (manager *Manager) SetHealth(ready func() bool) {
	manager.health = ready
}

// healthy reports whether this server is ready, by its check.
func (manager *Manager) healthy() bool {
	if manager.health == nil {
		return true
	}
	return manager.health()
}
