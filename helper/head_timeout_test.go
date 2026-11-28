package helper

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"testing"
	"time"
)

func testTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"app.example.com"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
}

func withHeadTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := HeadTimeout
	HeadTimeout = d
	t.Cleanup(func() { HeadTimeout = old })
}

// A plain connection that sends nothing is closed after HeadTimeout.
func TestSilentPlainConnectionIsClosed(t *testing.T) {
	withHeadTimeout(t, 200*time.Millisecond)
	l := NewListenerManager(nil)
	l.OnHTTPConn(func(net.Conn, *http.Request) {})
	server, client := net.Pipe()
	defer client.Close()
	done := make(chan error, 1)
	go func() { done <- l.handleConnection(server) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("silent connection returned without error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("silent plain connection was not closed")
	}
}

// A TLS connection that never sends its ClientHello is closed too: the handshake happens in the
// first read, which the deadline covers. This is the case on the visitor port.
func TestSilentTLSConnectionIsClosed(t *testing.T) {
	withHeadTimeout(t, 200*time.Millisecond)
	l := NewListenerManager(nil)
	l.OnHTTPConn(func(net.Conn, *http.Request) {})
	server, client := net.Pipe()
	defer client.Close()
	tc := tls.Server(server, testTLSConfig(t))
	done := make(chan error, 1)
	go func() { done <- l.handleConnection(tc) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("silent TLS connection returned without error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("silent TLS connection was not closed")
	}
}

// A TCP connection (not HTTP) handed on after its first bytes keeps working after HeadTimeout:
// the deadline is lifted before the connection goes to the TCP handler. HTTP connections are
// unaffected by this path, because ReadUntilHeadersEnd clears its own deadline.
func TestHandedOnTCPConnectionOutlivesHeadTimeout(t *testing.T) {
	withHeadTimeout(t, 150*time.Millisecond)
	handed := make(chan net.Conn, 1)
	l := NewListenerManager(nil)
	l.OnTCPConn(func(c net.Conn) { handed <- c })
	server, client := net.Pipe()
	defer client.Close()
	go l.handleConnection(server)

	if _, err := client.Write([]byte("\x00raw-first-bytes")); err != nil {
		t.Fatal(err)
	}
	var c net.Conn
	select {
	case c = <-handed:
	case <-time.After(3 * time.Second):
		t.Fatal("connection not handed on")
	}
	buf := make([]byte, 256)
	if _, err := c.Read(buf); err != nil {
		t.Fatalf("buffered bytes: %v", err)
	}

	// The reader starts after the head timeout has passed and before anything is written, so a
	// deadline still set makes this read fail at once; without one it waits for the write.
	time.Sleep(3 * HeadTimeout)
	got := make(chan string, 1)
	go func() {
		n, _ := c.Read(buf)
		got <- string(buf[:n])
	}()
	time.Sleep(20 * time.Millisecond)
	go client.Write([]byte("later"))
	select {
	case s := <-got:
		if s != "later" {
			t.Fatalf("connection cut after the head timeout: got %q", s)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connection cut after the head timeout: nothing read")
	}
}
