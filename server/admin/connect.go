package admin

import (
	"fmt"
	"strings"
)

// ConnectInfo is where clients connect: the tunnel host and the public port.
type ConnectInfo struct {
	TunnelHost string
	Port       int
}

// ClientInstructions is what the operator gives a client for a domain: the install command, and the
// command that registers the domain with its key. The panel and the console both show it.
func ClientInstructions(domain, key, version string, info ConnectInfo) string {
	ref := "main"
	if strings.HasPrefix(version, "v") {
		ref = version
	}
	server := fmt.Sprintf("https://%s:%d", info.TunnelHost, info.Port)
	return fmt.Sprintf(`1. On the client machine, install the client:
     curl -fsSL https://raw.githubusercontent.com/onnasoft/lipstick/%s/install.sh | sudo sh -s -- client

2. Register the domain. The client shows the fingerprint of the server's certificate and asks
   you to accept it. Check it against /etc/lipstick/certs/server.crt on this server first:
     sudo lipstick-client add -d %s -k %s -s %s -p 127.0.0.1:8082
     lipstick-client list
`, ref, domain, key, server)
}
