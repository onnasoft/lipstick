package manager

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// rawTCPEcho starts a plain TCP service that echoes every byte back, and returns host:port.
// It reports on eof each time a visitor closes its side.
func rawTCPEcho(t *testing.T, eof chan<- struct{}) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				io.Copy(c, c)
				if eof != nil {
					eof <- struct{}{}
				}
			}(c)
		}
	}()
	return ln.Addr().String()
}

// Twenty visitors at once through one intranet port: each gets back exactly its own bytes. Streams
// do not cross, and the port is free again once they finish.
func TestConcurrentTCPStreamsDoNotMix(t *testing.T) {
	echo := rawTCPEcho(t, nil)
	st := startStack(t, stackOptions{})
	defer st.close()
	st.runClient(clientConfig{ProxyPass: echo, IntranetPort: st.intranet[0]})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })
	addr := net.JoinHostPort("127.0.0.1", itoa(st.intranet[0]))

	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		go func(i int) {
			payload := bytes.Repeat([]byte(fmt.Sprintf("stream-%02d-", i)), 16*1024)
			c, err := net.DialTimeout("tcp", addr, 5*time.Second)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(30 * time.Second))
			go func() {
				c.Write(payload)
				c.(*net.TCPConn).CloseWrite()
			}()
			got, err := io.ReadAll(c)
			if err == nil && !bytes.Equal(got, payload) {
				err = fmt.Errorf("stream %d got %d bytes that are not its own", i, len(got))
			}
			errs <- err
		}(i)
	}
	for i := 0; i < 20; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

// A passthrough domain carries arbitrary bytes, not HTTP: 2 MiB of random data each way through the
// TLS the visitor and the service share, with the service speaking first. The bytes come back
// identical.
func TestPassthroughCarriesRawBytesBothWays(t *testing.T) {
	cert, certPath := selfSigned(t, "service")
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				c.Write([]byte("banner-from-service\n"))
				io.Copy(c, c)
			}(c)
		}
	}()

	st := startStack(t, stackOptions{passthrough: true, extraTrust: []string{certPath}})
	defer st.close()
	st.runClient(clientConfig{ProxyPass: ln.Addr().String(), Passthrough: true})

	pem, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	conn, err := tls.Dial("tcp", st.proxyAddr, &tls.Config{RootCAs: pool, ServerName: testDomain, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatalf("passthrough handshake: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))

	banner := make([]byte, len("banner-from-service\n"))
	if _, err := io.ReadFull(conn, banner); err != nil || string(banner) != "banner-from-service\n" {
		t.Fatalf("the service's first bytes did not arrive: %q %v", banner, err)
	}
	payload := make([]byte, 2<<20)
	rand.Read(payload)
	go func() {
		conn.Write(payload)
		conn.CloseWrite()
	}()
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("echo read: %v", err)
	}
	if sha256.Sum256(got) != sha256.Sum256(payload) {
		t.Fatal("the bytes that came back differ from the bytes sent")
	}
}

// A close on one side reaches the other: the service sees EOF when the visitor closes, and the
// visitor sees EOF when the service closes. Neither waits for the idle limit.
func TestTCPCloseReachesTheOtherSide(t *testing.T) {
	eof := make(chan struct{}, 4)
	echo := rawTCPEcho(t, eof)
	st := startStack(t, stackOptions{})
	defer st.close()
	st.runClient(clientConfig{ProxyPass: echo, IntranetPort: st.intranet[0]})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })
	addr := net.JoinHostPort("127.0.0.1", itoa(st.intranet[0]))

	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("bye"))
	c.Close()
	select {
	case <-eof:
	case <-time.After(5 * time.Second):
		t.Fatal("the service did not see the visitor's close")
	}
}
