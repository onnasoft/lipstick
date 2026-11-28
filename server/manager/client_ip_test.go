package manager

import "testing"

// The IP of a client is its address without the port.
func TestHostOfStripsThePort(t *testing.T) {
	cases := map[string]string{
		"203.0.113.7:51422": "203.0.113.7",
		"[::1]:36218":       "::1",
		"no-port-here":      "no-port-here",
	}
	for in, want := range cases {
		if got := hostOf(in); got != want {
			t.Errorf("hostOf(%q) = %q, want %q", in, got, want)
		}
	}
}
