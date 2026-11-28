package manager

import (
	"net"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/limits"
)

// A visitor that stops reading its reply is dropped after visitorWriteTimeout. Before the fix the
// relay blocked on the visitor forever, which pinned the visitor's connection slot.
func TestVisitorThatStopsReadingIsDropped(t *testing.T) {
	old := visitorWriteTimeout
	visitorWriteTimeout = 200 * time.Millisecond
	defer func() { visitorWriteTimeout = old }()

	hub := NewNetworkHub("app.example.com", nil, 1<<40)
	hub.pacer = limits.NewPacer(0, nil) // no bandwidth limit
	pipe, visitor := net.Pipe()         // the visitor side; the visitor never reads
	defer visitor.Close()
	destination, tunnel := net.Pipe()
	defer tunnel.Close()

	done := make(chan struct{})
	go func() {
		hub.syncConnections(pipe, destination)
		close(done)
	}()
	// The tunnel sends a reply the visitor will never read.
	go func() {
		buf := make([]byte, 64*1024)
		for {
			if _, err := tunnel.Write(buf); err != nil {
				return
			}
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("relay still blocked on a visitor that stopped reading")
	}
}
