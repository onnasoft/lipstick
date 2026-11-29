package manager

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/limits"
	"github.com/gorilla/websocket"
)

// wsEchoHTTP starts a local WebSocket service that echoes every message, and returns host:port.
func wsEchoHTTP(t *testing.T) string {
	t.Helper()
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			mt, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err := c.WriteMessage(mt, msg); err != nil {
				return
			}
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(mux)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return ln.Addr().String()
}

// dialWS opens a WebSocket to the stack's visitor port, through the tunnel, trusting the server.
func dialWS(t *testing.T, st *stack) *websocket.Conn {
	t.Helper()
	pem, err := os.ReadFile(st.caFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	d := websocket.Dialer{
		TLSClientConfig:  &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12},
		HandshakeTimeout: 10 * time.Second,
	}
	c, _, err := d.Dial("wss://"+st.proxyAddr+"/ws", http.Header{"Host": []string{"localhost"}})
	if err != nil {
		t.Fatalf("websocket through the tunnel: %v", err)
	}
	return c
}

// A WebSocket that keeps talking stays open through the tunnel for the whole exchange, and every
// message comes back.
func TestWebSocketStaysOpenWhileTalking(t *testing.T) {
	st := startStack(t, stackOptions{db: newTestDB(t)})
	defer st.close()
	st.runClient(clientConfig{ProxyPass: wsEchoHTTP(t)})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })

	c := dialWS(t, st)
	defer c.Close()
	deadline := time.Now().Add(12 * time.Second)
	sent := 0
	for time.Now().Before(deadline) {
		msg := []byte("tick")
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := c.WriteMessage(websocket.TextMessage, msg); err != nil {
			t.Fatalf("send after %d messages: %v", sent, err)
		}
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, back, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("the connection dropped after %d messages: %v", sent, err)
		}
		if string(back) != "tick" {
			t.Fatalf("echo %q", back)
		}
		sent++
		time.Sleep(time.Second)
	}
	if sent < 10 {
		t.Fatalf("only %d messages in 12 seconds", sent)
	}
}

// The visitor idle limit cuts a silent WebSocket, and spares one that sends pings: a ping is data in
// the connection, so it keeps the connection alive for the limit.
func TestWebSocketIdleLimit(t *testing.T) {
	settings := limits.Defaults()
	settings.VisitorIdleSeconds = 2

	t.Run("silent socket is cut", func(t *testing.T) {
		st := startStack(t, stackOptions{db: newTestDB(t)})
		defer st.close()
		st.manager.ConfigureLimits(settings)
		st.runClient(clientConfig{ProxyPass: wsEchoHTTP(t)})
		waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })

		c := dialWS(t, st)
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(8 * time.Second))
		start := time.Now()
		_, _, err := c.ReadMessage()
		took := time.Since(start)
		// The read deadline is 8 seconds. A cut is an early close of the connection, not a timeout of
		// our own read: a timeout would mean the socket was still open.
		var netErr net.Error
		if err == nil || (errorsAs(err, &netErr) && netErr.Timeout()) {
			t.Fatalf("a silent WebSocket was not cut by the idle limit (read ended with %v after %v)", err, took.Round(100*time.Millisecond))
		}
		if took > 6*time.Second {
			t.Fatalf("the silent WebSocket was cut after %v, not near the 2-second limit", took.Round(100*time.Millisecond))
		}
	})

	t.Run("pinging socket stays", func(t *testing.T) {
		st := startStack(t, stackOptions{db: newTestDB(t)})
		defer st.close()
		st.manager.ConfigureLimits(settings)
		st.runClient(clientConfig{ProxyPass: wsEchoHTTP(t)})
		waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })

		c := dialWS(t, st)
		defer c.Close()
		pongs := make(chan struct{}, 16)
		c.SetPongHandler(func(string) error { pongs <- struct{}{}; return nil })
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			tk := time.NewTicker(500 * time.Millisecond)
			defer tk.Stop()
			for {
				select {
				case <-stop:
					return
				case <-tk.C:
					c.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second))
				}
			}
		}()
		go func() {
			for {
				if _, _, err := c.ReadMessage(); err != nil {
					return
				}
			}
		}()
		time.Sleep(5 * time.Second) // well past the 2-second limit
		select {
		case <-pongs:
		case <-time.After(3 * time.Second):
			t.Fatal("no pong after 5 seconds of pings: the connection was cut by the idle limit")
		}
	})
}

// errorsAs is errors.As, named here so the test reads as a check of the error type.
func errorsAs(err error, target any) bool { return errors.As(err, target) }
