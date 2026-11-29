package manager

import (
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"
)

// slowHTTP starts a local service that answers after d, and returns host:port.
func slowHTTP(t *testing.T, d time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(d)
		fmt.Fprint(w, "finished")
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String()
}

// A visit in progress when shutdown begins finishes: the drain waits for it, and no new visit gets in.
func TestDrainLetsVisitInProgressFinish(t *testing.T) {
	st := startStack(t, stackOptions{db: newTestDB(t)})
	defer st.close()
	st.runClient(clientConfig{ProxyPass: slowHTTP(t, 1500*time.Millisecond)})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })

	type result struct {
		status int
		body   string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		c := st.visitorClient(t, st.caFile)
		resp, err := c.Get("https://localhost/")
		if err != nil {
			done <- result{err: err}
			return
		}
		defer resp.Body.Close()
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		done <- result{status: resp.StatusCode, body: string(buf[:n])}
	}()
	waitFor(t, "the visit to be in progress", func() bool { return st.manager.visitors.OpenConnections() == 1 })

	start := time.Now()
	st.proxy.Close()
	open := st.manager.Drain(10 * time.Second)
	waited := time.Since(start)
	if open != 0 {
		t.Fatalf("drain returned with %d visits still open", open)
	}
	if waited < 500*time.Millisecond {
		t.Fatalf("drain returned after %v, before the visit finished", waited)
	}

	res := <-done
	if res.err != nil || res.status != http.StatusOK || res.body != "finished" {
		t.Fatalf("the visit in progress was cut: %+v", res)
	}

	// The visitor listener is closed: a new visit cannot get in.
	c := st.visitorClient(t, st.caFile)
	c.Timeout = 3 * time.Second
	if resp, err := c.Get("https://localhost/"); err == nil {
		resp.Body.Close()
		t.Fatalf("a new visit got in during the drain: %d", resp.StatusCode)
	}
}

// A visit that does not finish does not hold the shutdown forever: the drain gives up at its timeout
// and reports how many visits were still open.
func TestDrainGivesUpAtTimeout(t *testing.T) {
	st := startStack(t, stackOptions{db: newTestDB(t)})
	defer st.close()
	st.runClient(clientConfig{ProxyPass: slowHTTP(t, 10*time.Second)})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })

	go func() {
		c := st.visitorClient(t, st.caFile)
		c.Timeout = 15 * time.Second
		if resp, err := c.Get("https://localhost/"); err == nil {
			resp.Body.Close()
		}
	}()
	waitFor(t, "the visit to be in progress", func() bool { return st.manager.visitors.OpenConnections() == 1 })

	st.proxy.Close()
	start := time.Now()
	open := st.manager.Drain(500 * time.Millisecond)
	if open != 1 {
		t.Fatalf("drain reported %d open visits, want 1", open)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("drain took %v with a 500ms timeout", took)
	}
}
