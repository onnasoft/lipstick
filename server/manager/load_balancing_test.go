package manager

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// namedHTTP starts a local service that answers with its own name, so a visit shows which holder
// served it. It returns host:port.
func namedHTTP(t *testing.T, name string) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, name)
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.Listener.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return ln.Addr().String()
}

// Two holders of one domain share the visits: with no client on the entry server, visits through it
// alternate between the holders, instead of all going to the freshest one.
func TestVisitsAreSharedAcrossHolders(t *testing.T) {
	database := newTestDB(t)
	bus := newMemBus()
	first := startStack(t, stackOptions{db: database, bus: bus})
	defer first.close()
	second := startStack(t, stackOptions{db: database, bus: bus})
	defer second.close()
	entry := startStack(t, stackOptions{db: database, bus: bus})
	defer entry.close()

	first.runClient(clientConfig{ProxyPass: namedHTTP(t, "first")})
	second.runClient(clientConfig{ProxyPass: namedHTTP(t, "second")})
	waitFor(t, "the entry server to learn both holders", func() bool {
		return len(entry.manager.cluster.peersFor(testDomain, time.Now())) == 2
	})

	counts := map[string]int{}
	for i := 0; i < 20; i++ {
		// A new connection per visit: a kept-alive connection is one visit's route, not many.
		c := entry.visitorClient(t, entry.caFile)
		c.Timeout = 10 * time.Second
		resp, err := c.Get("https://localhost/")
		if err != nil {
			t.Fatalf("visit %d: %v", i, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		counts[string(body)]++
	}
	if counts["first"] != 10 || counts["second"] != 10 {
		t.Fatalf("visits per holder: %v, want 10 and 10", counts)
	}
}
