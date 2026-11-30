package manager

import (
	"net"
	"testing"
)

// Junk sent to the public port must not stop the server: the next visit is still served. The
// public port now carries visitors and tunnel clients together, so this is where garbage lands.
func TestJunkOnThePublicPortDoesNotStopTheServer(t *testing.T) {
	st := startStack(t, stackOptions{})
	defer st.close()
	st.runClient(clientConfig{ProxyPass: localHTTP(t)})

	for _, junk := range []string{"\x00\x01garbage\r\n\r\n", "GET\r\n\r\n", "\x16\x03\x01\x00junk", "GET /_lipstick/mux HTTP/1.1\r\n\r\n"} {
		if c, err := net.Dial("tcp", st.proxyAddr); err == nil {
			c.Write([]byte(junk))
			c.Close()
		}
	}

	c := st.visitorClient(t, st.caFile)
	if status, _ := visitWithin(t, st, c, "/hello"); status != 200 {
		t.Fatalf("visit after junk: %d, want 200", status)
	}
}
