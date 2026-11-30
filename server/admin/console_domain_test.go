package admin

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/OnnaSoft/lipstick/server/auth"
)

type fakeDomains struct{ domains map[string]*auth.Domain }

func (f *fakeDomains) GetDomain(name string) (*auth.Domain, error) {
	if d, ok := f.domains[name]; ok {
		return d, nil
	}
	return nil, errors.New("not found")
}

func (f *fakeDomains) AddDomain(d *auth.Domain) error {
	f.domains[d.Name] = d
	return nil
}

func TestDomainCreatePrintsAKeyOnce(t *testing.T) {
	store := &fakeDomains{domains: map[string]*auth.Domain{}}
	var out, errOut bytes.Buffer
	if code := RunDomainConsole(store, []string{"create", "-name", "app.home.arpa"}, &out, &errOut, ConnectInfo{TunnelHost: "home.arpa", Port: 5050}, "v0.2.5"); code != 0 {
		t.Fatalf("create exit %d: %s", code, errOut.String())
	}
	d := store.domains["app.home.arpa"]
	if d == nil || len(d.ApiKey) < 32 {
		t.Fatalf("domain not stored with a long key: %+v", d)
	}
	if !strings.Contains(out.String(), "key: "+d.ApiKey) {
		t.Fatalf("printed output does not carry the stored key: %q", out.String())
	}

	var again bytes.Buffer
	if code := RunDomainConsole(store, []string{"create", "-name", "app.home.arpa"}, &again, &errOut, ConnectInfo{}, ""); code == 0 {
		t.Fatal("a second create of the same domain succeeded")
	}
}

func TestDomainCreateRefusesBadNames(t *testing.T) {
	store := &fakeDomains{domains: map[string]*auth.Domain{}}
	var out, errOut bytes.Buffer
	for _, name := range []string{"", "Bad Name", "under_score.example.com"} {
		args := []string{"create"}
		if name != "" {
			args = append(args, "-name", name)
		}
		if code := RunDomainConsole(store, args, &out, &errOut, ConnectInfo{}, ""); code == 0 {
			t.Errorf("name %q accepted", name)
		}
	}
	if len(store.domains) != 0 {
		t.Fatalf("refused names were stored: %v", store.domains)
	}
}
