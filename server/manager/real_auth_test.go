package manager

import (
	"fmt"
	"testing"
	"time"

	"github.com/OnnaSoft/lipstick/server/config"
	"github.com/OnnaSoft/lipstick/server/db"
	"github.com/OnnaSoft/lipstick/server/subscriptions"
	"github.com/OnnaSoft/lipstick/server/testservices"
)

// NATS with a token: the server refuses a wrong or missing token, and accepts the right one. Needs
// a NATS started with --auth, named by auth_url and token in testservices/services.yml.
func TestNATSRefusesWrongAndMissingTokens(t *testing.T) {
	auth := testservices.NatsAuthServer(t)
	url, token := auth.URL, auth.Token
	if _, err := subscriptions.NewSubscriptionManager(config.NatsConfig{URL: url}); err == nil {
		t.Fatal("NATS accepted a connection with no token")
	}
	if _, err := subscriptions.NewSubscriptionManager(config.NatsConfig{URL: url, Token: token + "-wrong"}); err == nil {
		t.Fatal("NATS accepted a wrong token")
	}
	mgr, err := subscriptions.NewSubscriptionManager(config.NatsConfig{URL: url, Token: token})
	if err != nil {
		t.Fatalf("right token refused: %v", err)
	}
	defer mgr.Close()
	bus := natsBus{mgr: mgr}
	topic := fmt.Sprintf("lipstick.test.auth.%d", time.Now().UnixNano())
	got := make(chan []byte, 1)
	if err := bus.SubscribeBroadcast(topic, func(d []byte) { got <- d }); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(topic, []byte("authenticated")); err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-got:
		if string(d) != "authenticated" {
			t.Fatalf("got %q", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("authenticated message never arrived")
	}
}

// PostgreSQL with a password: a wrong password is refused at connection time.
func TestPostgresWrongPasswordIsRefused(t *testing.T) {
	conf := pgConfig(t)
	bad := conf
	bad.Password = conf.Password + "-wrong"
	if _, err := db.NewConnection(bad); err == nil {
		t.Fatal("PostgreSQL accepted a wrong password")
	}
}
