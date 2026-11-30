package config

import (
	"strings"
	"testing"
)

// A single server does not use NATS: a configuration without nats.url is valid.
func TestSingleServerNeedsNoNats(t *testing.T) {
	c := validConfig()
	c.Nats = NatsConfig{}
	if err := c.Validate(); err != nil {
		t.Fatalf("single server without NATS rejected: %v", err)
	}
}

// A cluster does need NATS, because the servers find each other through it.
func TestClusterNeedsNats(t *testing.T) {
	c := validConfig()
	c.Nats = NatsConfig{}
	c.Cluster = &ClusterConfig{AdvertiseAddress: "a.internal:5051"}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "nats.url") {
		t.Fatalf("cluster without nats.url not reported: %v", err)
	}
}

// A URL given for a single server is still checked.
func TestSingleServerChecksAGivenNatsURL(t *testing.T) {
	c := validConfig()
	c.Nats = NatsConfig{URL: "http://nats:4222"}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "nats.url") {
		t.Fatalf("bad nats.url on a single server not reported: %v", err)
	}
}
