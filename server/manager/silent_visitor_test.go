package manager

import (
	"io"
	"net"
	"testing"
	"time"
)

// A visitor that connects and sends nothing is dropped after visitorHeadTimeout. Before the
// fix such a connection was held forever: it was never admitted, so no limit counted it.
func TestSilentVisitorIsDroppedAfterHeadTimeout(t *testing.T) {
	old := visitorHeadTimeout
	visitorHeadTimeout = 200 * time.Millisecond
	defer func() { visitorHeadTimeout = old }()

	cl := &CustomListener{conn: make(chan net.Conn, 1)}
	serverSide, visitor := net.Pipe()
	defer visitor.Close()
	done := make(chan struct{})
	go func() {
		cl.handle(serverSide)
		close(done)
	}()

	visitor.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadAll(visitor); err != nil && err != io.EOF && err != io.ErrClosedPipe {
		// The read deadline of the test itself firing means the server never closed the connection.
		t.Fatalf("silent visitor was not dropped: %v", err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler still waiting for the silent visitor")
	}
}

// A connection that sent its head in time keeps working after the head timeout has passed:
// the deadline is lifted before the connection is handed on.
func TestHandedOnConnectionOutlivesHeadTimeout(t *testing.T) {
	old := visitorHeadTimeout
	visitorHeadTimeout = 150 * time.Millisecond
	defer func() { visitorHeadTimeout = old }()

	cl := &CustomListener{conn: make(chan net.Conn, 1)}
	serverSide, visitor := net.Pipe()
	defer visitor.Close()
	go cl.handle(serverSide)

	if _, err := visitor.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	var handed net.Conn
	select {
	case handed = <-cl.conn:
	case <-time.After(3 * time.Second):
		t.Fatal("request not handed on")
	}
	buf := make([]byte, 256)
	if _, err := handed.Read(buf); err != nil {
		t.Fatalf("buffered head: %v", err)
	}

	// Wait past the head timeout, then send more: a connection still held by the head deadline
	// is cut before this arrives. The read has no deadline of its own, so it is bounded by the
	// select below instead.
	time.Sleep(3 * visitorHeadTimeout)
	go visitor.Write([]byte("later"))
	got := make(chan string, 1)
	go func() {
		n, _ := handed.Read(buf)
		got <- string(buf[:n])
	}()
	select {
	case s := <-got:
		if s != "later" {
			t.Fatalf("connection cut after the head timeout: got %q", s)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connection cut after the head timeout: nothing read")
	}
}
