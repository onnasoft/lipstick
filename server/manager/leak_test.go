package manager

import (
	"flag"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	"gorm.io/gorm"
)

// The leak tests repeat whole lifecycles and compare what is still held afterwards. Slow, so they run
// only when asked for: go test ./manager -run Leak -args -leaks
var leaksRun = flag.Bool("leaks", false, "run the resource leak tests (slow)")

// openFiles counts this process's open file descriptors (Linux).
func openFiles(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("no /proc/self/fd on this system")
	}
	return len(entries)
}

// settle lets the goroutines of a finished lifecycle end, then reads the counts.
func settle() (goroutines int) {
	for i := 0; i < 20; i++ {
		runtime.GC()
		time.Sleep(100 * time.Millisecond)
	}
	return runtime.NumGoroutine()
}

// One full lifecycle: a server with a client, visits, then everything the lifecycle owns is closed. The
// database and the local service are made once by the test: their helpers close at the end of the test,
// so making them per cycle would count as a leak that is not in the server.
func lifecycle(t *testing.T, database *gorm.DB, service string) {
	t.Helper()
	st := startStack(t, stackOptions{db: database})
	st.runClient(clientConfig{ProxyPass: service})
	waitFor(t, "the client to connect", func() bool { return len(listedClientIDs(st.manager)) == 1 })
	for i := 0; i < 20; i++ {
		c := st.visitorClient(t, st.caFile)
		c.Timeout = 10 * time.Second
		resp, err := c.Get("https://localhost/hello")
		if err != nil {
			t.Fatalf("visit %d: %v", i, err)
		}
		resp.Body.Close()
		c.Transport.(*http.Transport).CloseIdleConnections()
	}
	st.close()
}

// Each lifecycle leaves nothing behind: after the first one (which warms up the process), the open
// files and goroutines after each further lifecycle are the same as after the first.
func TestLeakLifecyclesLeaveNothingBehind(t *testing.T) {
	if !*leaksRun {
		t.Skip("leak tests run with: go test ./manager -run Leak -args -leaks")
	}
	database := newTestDB(t)
	service := localHTTP(t)
	lifecycle(t, database, service)
	baseFiles, baseGoroutines := openFiles(t), settle()
	t.Logf("after warm-up: %d files, %d goroutines", baseFiles, baseGoroutines)

	for cycle := 1; cycle <= 20; cycle++ {
		lifecycle(t, database, service)
		files, goroutines := openFiles(t), settle()
		t.Logf("after cycle %d: %d files, %d goroutines", cycle, files, goroutines)
		if files > baseFiles+5 {
			t.Fatalf("open files grew from %d to %d after %d lifecycles", baseFiles, files, cycle)
		}
		if goroutines > baseGoroutines+10 {
			t.Fatalf("goroutines grew from %d to %d after %d lifecycles", baseGoroutines, goroutines, cycle)
		}
	}
}
