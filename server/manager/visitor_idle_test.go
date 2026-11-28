package manager

import (
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/limits"
)

// An admitted visitor connection silent in both directions, with no request waiting, is closed
// after the idle timeout.
func TestIdleVisitorConnectionIsClosed(t *testing.T) {
	hub := NewNetworkHub("app.example.com", nil, 1<<40)
	hub.pacer = limits.NewPacer(0, nil)
	hub.idleTimeout = 300 * time.Millisecond
	pipe, visitor := net.Pipe()
	defer visitor.Close()
	destination, tunnel := net.Pipe()
	defer tunnel.Close()

	done := make(chan struct{})
	go func() {
		hub.syncConnections(pipe, destination)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("idle visitor connection not closed")
	}
}

// A request still waiting for its reply is not idle: the connection lives until the backend
// timeout answers it with 504.
func TestRequestInFlightIsNotClosedAsIdle(t *testing.T) {
	oldBackend := backendResponseTimeout
	backendResponseTimeout = 2 * time.Second
	defer func() { backendResponseTimeout = oldBackend }()

	hub := NewNetworkHub("app.example.com", nil, 1<<40)
	hub.pacer = limits.NewPacer(0, nil)
	hub.idleTimeout = 300 * time.Millisecond
	pipe, visitor := net.Pipe()
	defer visitor.Close()
	destination, tunnel := net.Pipe()
	defer tunnel.Close()

	start := time.Now()
	done := make(chan struct{})
	go func() {
		hub.syncConnections(pipe, destination)
		close(done)
	}()
	// The visitor sends a request; the backend (tunnel side) never answers.
	go visitor.Write([]byte("GET / HTTP/1.1\r\nHost: app.example.com\r\n\r\n"))
	go io.Copy(io.Discard, tunnel)

	visitor.SetReadDeadline(time.Now().Add(5 * time.Second))
	reply := make([]byte, 256)
	n, _ := visitor.Read(reply)
	if !strings.HasPrefix(string(reply[:n]), "HTTP/1.1 504") {
		t.Fatalf("request in flight: visitor got %q, want a 504", reply[:n])
	}
	if elapsed := time.Since(start); elapsed < backendResponseTimeout {
		t.Fatalf("request in flight closed after %v, before the backend timeout", elapsed)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("connection not closed after the 504")
	}
}

// The setting: 0 is the default, a negative value turns the check off, a positive value is seconds.
func TestVisitorIdleSetting(t *testing.T) {
	m := &Manager{}
	m.settings.VisitorIdleSeconds = 0
	if got := m.visitorIdle(); got != defaultVisitorIdle {
		t.Fatalf("0: %v, want the default %v", got, defaultVisitorIdle)
	}
	m.settings.VisitorIdleSeconds = -1
	if got := m.visitorIdle(); got != 0 {
		t.Fatalf("-1: %v, want disabled", got)
	}
	m.settings.VisitorIdleSeconds = 90
	if got := m.visitorIdle(); got != 90*time.Second {
		t.Fatalf("90: %v", got)
	}
}
