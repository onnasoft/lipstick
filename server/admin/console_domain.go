package admin

import (
	"flag"
	"fmt"
	"io"

	"github.com/OnnaSoft/lipstick/server/auth"
)

// DomainStore is what the domain console command needs from the auth manager.
type DomainStore interface {
	GetDomain(name string) (*auth.Domain, error)
	AddDomain(domain *auth.Domain) error
}

const domainConsoleUsage = `usage: lipstick-server domain create -name NAME

Creates a domain with a new key, and prints the domain and its key once.
Run it on the machine where the server is installed. It does not need a key.
`

// RunDomainConsole runs "domain create" from the server console and returns the exit code.
// The key it prints is the one the client uses with -k. It is shown only here.
func RunDomainConsole(store DomainStore, args []string, out, errOut io.Writer, info ConnectInfo, version string) int {
	if len(args) == 0 || args[0] != "create" {
		fmt.Fprint(errOut, domainConsoleUsage)
		return 2
	}
	fs := flag.NewFlagSet("domain create", flag.ContinueOnError)
	fs.SetOutput(errOut)
	name := fs.String("name", "", "domain name, for example app.example.com")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *name == "" {
		fmt.Fprintln(errOut, "-name is required")
		return 2
	}
	if err := validDomainName(*name); err != nil {
		fmt.Fprintln(errOut, "error:", err)
		return 1
	}
	if _, err := store.GetDomain(*name); err == nil {
		fmt.Fprintf(errOut, "error: domain %q already exists\n", *name)
		return 1
	}
	key, err := newAPIKey()
	if err != nil {
		fmt.Fprintln(errOut, "error: cannot make a key:", err)
		return 1
	}
	if err := store.AddDomain(&auth.Domain{Name: *name, ApiKey: key}); err != nil {
		fmt.Fprintln(errOut, "error: cannot add the domain:", err)
		return 1
	}
	fmt.Fprintf(out, "domain: %s\nkey: %s\n\n%s", *name, key, ClientInstructions(*name, key, version, info))
	return 0
}
