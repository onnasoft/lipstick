package manager

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/OnnaSoft/lipstick/helper"
	"github.com/OnnaSoft/lipstick/logger"
)

// The control paths live on the tunnel host only (proxy.tunnel_host), under /_lipstick/. A
// visitor domain never gets them, so a visitor's own paths cannot collide with them.
const (
	controlPath      = "/_lipstick/control"
	tunnelPathPrefix = "/_lipstick/tunnel/"
	muxPath          = "/_lipstick/mux"
	relayPath        = "/_lipstick/relay"

	controlUnavailable = "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
	controlNotFound    = "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
)

// acceptRetryDelay is the pause after a temporary accept error, before the next attempt.
const acceptRetryDelay = 100 * time.Millisecond

// errConnHandedOver ends the one-connection server after its connection.
var errConnHandedOver = errors.New("control connection handed over")

// SetTunnelHost sets the subdomain that serves the control paths. It comes from
// proxy.tunnel_host.
func (manager *Manager) SetTunnelHost(host string) {
	manager.tunnelHost = strings.ToLower(host)
}

// isTunnelHost reports whether a request's host is the tunnel host.
func (manager *Manager) isTunnelHost(host string) bool {
	return manager.tunnelHost != "" && strings.ToLower(strings.Split(host, ":")[0]) == manager.tunnelHost
}

// isDraining reports whether the server is shutting down: it takes no new control connection.
func (manager *Manager) isDraining() bool {
	manager.listenMu.Lock()
	defer manager.listenMu.Unlock()
	return manager.draining
}

// requestDomain is the visitor domain a control request is for: the DomainHeader value.
func requestDomain(req *http.Request) string {
	return strings.ToLower(strings.TrimSpace(req.Header.Get(helper.DomainHeader)))
}

// handleControl serves a request for the tunnel host. The proxy has read the request head and
// put it back unread, so conn starts with the head.
func (manager *Manager) handleControl(conn net.Conn, req *http.Request) {
	if manager.isDraining() {
		conn.Write([]byte(controlUnavailable))
		conn.Close()
		return
	}

	path := req.URL.Path
	if path == controlPath {
		// The control connection is answered by the router, which reads the head itself and
		// hijacks the connection for the tunnel.
		manager.serveControlConn(conn)
		return
	}

	// The other paths read their own head: consume it, so what follows is the tunnel stream.
	if _, err := helper.ReadUntilHeadersEnd(conn); err != nil {
		conn.Close()
		return
	}
	conn.SetReadDeadline(time.Time{})

	switch {
	case strings.HasPrefix(path, tunnelPathPrefix) && len(path) > len(tunnelPathPrefix):
		manager.handleTunnel(conn, req, strings.TrimPrefix(path, tunnelPathPrefix))
	case path == muxPath:
		logger.Default.Debug("Handling mux connection")
		manager.handleMux(conn, req)
	case path == relayPath:
		logger.Default.Debug("Handling relayed visitor")
		manager.handleRelay(conn, req)
	default:
		conn.Write([]byte(controlNotFound))
		conn.Close()
	}
}

// serveControlConn runs the router on this one connection. The router reads the request and
// hijacks the connection when the tunnel is set up, so the same code as before serves it.
func (manager *Manager) serveControlConn(conn net.Conn) {
	srv := &http.Server{
		Handler:           manager.engine,
		ReadHeaderTimeout: helper.HeadTimeout,
		IdleTimeout:       helper.HeadTimeout,
	}
	// Serve returns when the single connection has been handed over and Accept fails again.
	srv.Serve(&singleConnListener{conn: conn})
}

// singleConnListener hands out one connection, then fails.
type singleConnListener struct {
	mu   sync.Mutex
	conn net.Conn
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn == nil {
		return nil, errConnHandedOver
	}
	c := l.conn
	l.conn = nil
	return c, nil
}

func (l *singleConnListener) Close() error { return nil }

func (l *singleConnListener) Addr() net.Addr { return &net.TCPAddr{} }
