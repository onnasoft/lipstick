package manager

import (
	"testing"

	"github.com/OnnaSoft/lipstick/server/limits"
)

// Limits returns the settings the manager was configured with.
func TestLimitsReturnsConfiguredSettings(t *testing.T) {
	m := &Manager{}
	m.ConfigureLimits(limits.Settings{ConnsPerIP: 7, DomainBandwidth: 1000})
	if got := m.Limits(); got.ConnsPerIP != 7 || got.DomainBandwidth != 1000 {
		t.Fatalf("limits %+v", got)
	}
}
