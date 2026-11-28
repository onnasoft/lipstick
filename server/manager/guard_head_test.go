package manager

import (
	"net"
	"testing"
	"time"
)

// On a restricted domain a visitor that stops in the middle of a request head, or that sends
// nothing before its next request, is closed after guardHeadTimeout.
func TestRestrictedVisitorStalledInHeadIsClosed(t *testing.T) {
	old := guardHeadTimeout
	guardHeadTimeout = 200 * time.Millisecond
	defer func() { guardHeadTimeout = old }()

	for name, partial := range map[string]string{"silent": "", "partial head": "GET / HTTP/1.1\r\nHost: x"} {
		visitor, client := net.Pipe()
		stream, backend := net.Pipe()
		defer backend.Close()
		done := make(chan struct{})
		go func() {
			serveRestrictedConn(visitor, stream, nil, func(int64) {})
			close(done)
		}()
		if partial != "" {
			go client.Write([]byte(partial))
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: restricted visitor kept open", name)
		}
		client.Close()
	}
}
