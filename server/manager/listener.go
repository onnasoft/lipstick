package manager

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/OnnaSoft/lipstick/helper"
	"github.com/OnnaSoft/lipstick/logger"
)

// acceptRetryDelay pauses after a transient Accept error, such as running out
// of file descriptors, so the loop does not spin.
const acceptRetryDelay = 100 * time.Millisecond

type CustomListener struct {
	net.Listener
	conn     chan net.Conn
	closed   bool
	manager  *Manager
	stopOnce sync.Once // closes conn exactly once, from either side that stops first
}

// stop ends Accept: it closes the channel it reads from, once.
func (cl *CustomListener) stop() {
	cl.stopOnce.Do(func() { close(cl.conn) })
}

func NewCustomListener(l net.Listener, manager *Manager) *CustomListener {
	cl := &CustomListener{
		Listener: l,
		conn:     make(chan net.Conn),
		manager:  manager,
	}
	go cl.acceptConnections()
	return cl
}

// Accept only ever returns connections that gin should serve. Errors from a
// single bad client are handled inside handle and never reach this method:
// http.Server.Serve stops for good on any Accept error, which would take the
// whole manager down.
func (cl *CustomListener) Accept() (net.Conn, error) {
	conn, ok := <-cl.conn
	if !ok {
		return nil, errors.New("listener closed")
	}
	return conn, nil
}

func (cl *CustomListener) Close() error {
	if cl.closed {
		logger.Default.Debug("Listener already closed")
		return nil
	}
	cl.closed = true
	cl.stop()
	err := cl.Listener.Close()
	if err != nil {
		logger.Default.Error("Error closing listener:", err)
	}
	return err
}

// reject drops a connection that cannot be served. It only affects that one
// client; the listener keeps accepting.
func (cl *CustomListener) reject(conn net.Conn, reason string, err error) {
	logger.Default.Error(reason, err)
	conn.Close()
}

func (cl *CustomListener) handle(conn net.Conn) {
	// The visitor must send its request head in time. The deadline is lifted before the
	// connection is handed on, so a relayed connection is not cut by it.
	conn.SetReadDeadline(time.Now().Add(visitorHeadTimeout))
	buffer := make([]byte, 1024)
	n, err := conn.Read(buffer)
	if err != nil {
		cl.reject(conn, "Error reading from connection:", err)
		return
	}

	requestLine, url, valid := parseRequest(buffer[:n])
	if !valid {
		cl.reject(conn, "Invalid request received:", errors.New(requestLine))
		return
	}

	urlsToIgnore := []string{"/", "/health"}
	if slices.Contains(urlsToIgnore, url) {
		logger.Default.Debug("Request to ignored URL:", url)
		conn.SetReadDeadline(time.Time{})
		cl.conn <- helper.NewConnWithBuffer(conn, buffer[:n])
		return
	}

	if strings.HasPrefix(url, "/") && len(url) > 1 && strings.Count(url, "/") == 1 {
		ticket := url[1:]
		// The buffered bytes stay with wconn: a mux session reads what follows the headers.
		wconn := helper.NewConnWithBuffer(conn, buffer[:n])
		b, err := helper.ReadUntilHeadersEnd(wconn)
		if err != nil {
			cl.reject(conn, "Error reading headers from connection:", err)
			return
		}
		conn.SetReadDeadline(time.Time{})
		req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(b)))
		if err != nil {
			cl.reject(conn, "Error reading HTTP request:", err)
			return
		}
		if ticket == "relay" {
			logger.Default.Debug("Handling relayed visitor")
			cl.manager.handleRelay(wconn, req)
			return
		}
		if ticket == "mux" {
			logger.Default.Debug("Handling mux connection")
			cl.manager.handleMux(wconn, req)
			return
		}
		logger.Default.Debug("Handling tunnel with ticket:", ticket)
		cl.manager.handleTunnel(wconn, req, ticket)
		return
	}

	cl.reject(conn, "Invalid request with line:", errors.New(requestLine))
}

func (cl *CustomListener) acceptConnections() {
	for {
		conn, err := cl.Listener.Accept()
		if err != nil {
			// The underlying listener can be closed without going through
			// CustomListener.Close. Stop then, instead of retrying forever.
			if cl.closed || errors.Is(err, net.ErrClosed) {
				// Accept waits on conn: end it too, or the server serving this listener waits forever.
				cl.stop()
				logger.Default.Debug("Stopped accepting connections, listener is closed")
				return
			}
			logger.Default.Error("Error accepting connection:", err)
			time.Sleep(acceptRetryDelay)
			continue
		}
		logger.Default.Debug("New connection accepted")
		go cl.handle(conn)
	}
}

func parseRequest(buffer []byte) (requestLine, url string, valid bool) {
	lines := bytes.Split(buffer, []byte("\n"))
	if len(lines) == 0 {
		logger.Default.Error("Received empty request buffer")
		return "", "", false
	}
	requestLine = string(lines[0])
	parts := strings.Fields(requestLine)
	if len(parts) < 2 {
		logger.Default.Error("Invalid request line format:", requestLine)
		return requestLine, "", false
	}
	url = strings.Split(parts[1], "?")[0]
	return requestLine, url, true
}

// visitorHeadTimeout bounds how long a new connection to this listener (the manager port, where
// tunnel clients connect) may take to send its request head. A connection that stays silent
// longer is dropped. The visitor port is handled by helper.HeadTimeout.
var visitorHeadTimeout = 10 * time.Second
