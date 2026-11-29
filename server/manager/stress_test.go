package manager

import (
	"flag"
	"net/http"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/limits"
)

// The stress tests are slow, so they run only when asked for: go test ./manager -run Stress -args -stress
var stressRun = flag.Bool("stress", false, "run the stress tests (slow)")

func requireStress(t *testing.T) {
	t.Helper()
	if !*stressRun {
		t.Skip("stress tests run with: go test ./manager -run Stress -args -stress")
	}
}

// roomyLimits lifts the per-address and per-domain limits, so the load measures the path, not the cap.
func roomyLimits() limits.Settings {
	s := limits.Defaults()
	s.VisitorIPRate, s.VisitorIPBurst = 1e6, 1e6
	s.DomainRate, s.DomainBurst = 1e6, 1e6
	s.ConnsPerIP, s.ConnsPerDomain = 100000, 100000
	return s
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted))*p) - 1
	if idx < 0 {
		idx = 0
	}
	return sorted[idx]
}

// load runs workers visitors for d, each doing requests in a loop. keepAlive picks one connection per
// worker, or a new connection per request. It returns the counts and the latencies.
func load(t *testing.T, st *stack, workers int, d time.Duration, keepAlive bool) (ok, failed int64, lat []time.Duration) {
	t.Helper()
	var okN, failN atomic.Int64
	var mu sync.Mutex
	var wg sync.WaitGroup
	stop := time.Now().Add(d)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := st.visitorClient(t, st.caFile)
			c.Timeout = 10 * time.Second
			tr := c.Transport.(*http.Transport)
			tr.DisableKeepAlives = !keepAlive
			// Close the idle keep-alive connections when the load ends, as a finished client does.
			defer tr.CloseIdleConnections()
			var mine []time.Duration
			for time.Now().Before(stop) {
				start := time.Now()
				resp, err := c.Get("https://localhost/hello")
				if err != nil {
					failN.Add(1)
					continue
				}
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					okN.Add(1)
					mine = append(mine, time.Since(start))
				} else {
					failN.Add(1)
				}
			}
			mu.Lock()
			lat = append(lat, mine...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	return okN.Load(), failN.Load(), lat
}

// Keep-alive visitors through the tunnel, 20 at a time: no failed request, the latency stays in a sane
// range, and the goroutines do not grow with the number of requests. The local service keeps its own
// connections open without an idle limit, so the count does not return to where it started; what
// must not happen is growth that follows the request count.
func TestStressKeepAliveThroughTunnel(t *testing.T) {
	requireStress(t)
	st := startStack(t, stackOptions{db: newTestDB(t)})
	defer st.close()
	st.manager.ConfigureLimits(roomyLimits())
	st.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })

	ok, failed, lat := load(t, st, 20, 5*time.Second, true)
	after5 := runtime.NumGoroutine()
	t.Logf("keep-alive, 5s: %d ok, %d failed, p50 %v, p99 %v", ok, failed, percentile(lat, 0.50), percentile(lat, 0.99))

	ok2, failed2, lat2 := load(t, st, 20, 15*time.Second, true)
	after20 := runtime.NumGoroutine()
	t.Logf("keep-alive, 15s more: %d ok, %d failed, p50 %v, p99 %v, %.0f req/s, goroutines %d -> %d",
		ok2, failed2, percentile(lat2, 0.50), percentile(lat2, 0.99), float64(ok2)/15, after5, after20)

	if failed+failed2 != 0 {
		t.Fatalf("%d requests failed under load", failed+failed2)
	}
	if ok2 < 1000 {
		t.Fatalf("only %d requests in 15 seconds", ok2)
	}
	if p99 := percentile(lat2, 0.99); p99 > 500*time.Millisecond {
		t.Fatalf("p99 %v under load", p99)
	}
	// Three times the requests, the same pool: the goroutines must not follow the requests.
	if after20-after5 > 30 {
		t.Fatalf("goroutines grew from %d to %d over %d more requests: a leak per request", after5, after20, ok2)
	}
}

// A new connection for every request, 10 at a time, for 10 seconds: the handshakes keep up and no
// request fails.
func TestStressNewConnectionsThroughTunnel(t *testing.T) {
	requireStress(t)
	st := startStack(t, stackOptions{db: newTestDB(t)})
	defer st.close()
	st.manager.ConfigureLimits(roomyLimits())
	st.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })

	ok, failed, lat := load(t, st, 10, 10*time.Second, false)
	t.Logf("new connections: %d ok, %d failed, p50 %v, p99 %v, %.0f req/s",
		ok, failed, percentile(lat, 0.50), percentile(lat, 0.99), float64(ok)/10)
	if failed != 0 {
		t.Fatalf("%d requests failed under load", failed)
	}
}

// With the default limits, one address flooding the server with new connections is held back: the
// burst gets in, the rest is refused, and the server still serves once the flood stops.
func TestStressFloodIsRefusedAndServiceRecovers(t *testing.T) {
	requireStress(t)
	st := startStack(t, stackOptions{db: newTestDB(t)})
	defer st.close()
	st.runClient(clientConfig{ProxyPass: localHTTP(t)})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })

	var served, refused atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < 20; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				c := st.visitorClient(t, st.caFile)
				c.Timeout = 5 * time.Second
				c.Transport.(*http.Transport).DisableKeepAlives = true
				resp, err := c.Get("https://localhost/hello")
				if err != nil {
					refused.Add(1)
					continue
				}
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					served.Add(1)
				} else {
					refused.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	t.Logf("flood: %d served, %d refused", served.Load(), refused.Load())
	if refused.Load() == 0 {
		t.Fatal("an address flooding the server was never refused")
	}
	if served.Load() < 100 {
		t.Fatalf("only %d served: the burst allowance was not honoured", served.Load())
	}

	time.Sleep(2 * time.Second)
	resp, body := getBody(t, st.visitorClient(t, st.caFile), "/hello")
	if resp.StatusCode != http.StatusOK || body != "hello from the local service" {
		t.Fatalf("after the flood: %d %q", resp.StatusCode, body)
	}
}
