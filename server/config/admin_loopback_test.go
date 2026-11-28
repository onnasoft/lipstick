package config

import (
	"strings"
	"testing"
)

// The admin API must stay on the loopback interface: a public address is refused at startup.
func TestAdminAddressMustBeLoopback(t *testing.T) {
	for _, addr := range []string{":5052", "0.0.0.0:5052", "192.168.1.10:5052", "[::]:5052"} {
		c := validConfig()
		c.Admin.Address = addr
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("admin %q accepted: %v", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:5052", "[::1]:5052", "localhost:5052"} {
		c := validConfig()
		c.Admin.Address = addr
		if err := c.Validate(); err != nil {
			t.Errorf("loopback admin %q refused: %v", addr, err)
		}
	}
}
