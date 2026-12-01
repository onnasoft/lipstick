package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
)

// Commands lists the subcommands Main runs.
var Commands = []string{"daemon", "add", "remove", "list", "logs"}

// IsCommand reports whether a command-line word is one of the supervisor's subcommands.
func IsCommand(word string) bool {
	for _, c := range Commands {
		if c == word {
			return true
		}
	}
	return false
}

// stringList is a flag that can be given several times.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// Main runs one subcommand and returns the exit code. args[0] is the subcommand.
func Main(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		return usage(errOut)
	}
	cmd, rest := args[0], args[1:]
	fs := flag.NewFlagSet("lipstick-client "+cmd, flag.ContinueOnError)
	fs.SetOutput(errOut)
	registry := fs.String("r", DefaultRegistry, "registry file of the domains")
	state := fs.String("state", DefaultState, "state directory (status, logs, per-domain configuration)")

	switch cmd {
	case "daemon":
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		return runDaemon(*registry, *state, errOut)

	case "add":
		var (
			domain = fs.String("d", "", "the domain to register, for example app.example.com")
			key    = fs.String("k", "", "the domain key the server gave it")
			server = fs.String("s", "", "the server's tunnel URL, https://host:port")
			ca     = fs.String("ca", "", "absolute path of the server's CA certificate. Without it, the certificate is shown and you are asked to accept it")
			proxy  stringList
		)
		fs.Var(&proxy, "p", "local service to expose, host:port (repeat for more)")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		return add(*registry, Entry{Domain: *domain, APISecret: *key, ServerURL: *server, ProxyPass: proxy, CAFile: *ca}, os.Stdin, out, errOut)

	case "remove":
		domain := fs.String("d", "", "the domain to unregister")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		return remove(*registry, *domain, out, errOut)

	case "list":
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		return list(*registry, *state, out, errOut)

	case "logs":
		domain := fs.String("d", "", "the domain whose log to show")
		lines := fs.Int("n", 50, "how many last lines")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		return logs(*state, *domain, *lines, out, errOut)
	}
	return usage(errOut)
}

func usage(w io.Writer) int {
	fmt.Fprint(w, `usage:
  lipstick-client add -d DOMAIN -k KEY -s https://SERVER:PORT -p HOST:PORT [-p ...] [-ca /abs/server.crt]
                                       (without -ca: shows the server's certificate and asks to accept it)
  lipstick-client remove -d DOMAIN
  lipstick-client list
  lipstick-client logs -d DOMAIN [-n 50]
  lipstick-client daemon            (run by the service; not needed by hand)
  lipstick-client -c FILE           (run one domain from a configuration file)

Add and remove need root: they change the registry (`+DefaultRegistry+`).
`)
	return 2
}

func add(registry string, e Entry, in io.Reader, out, errOut io.Writer) int {
	if err := e.Validate(); err != nil {
		fmt.Fprintln(errOut, "error:", err)
		return 2
	}
	entries, err := Load(registry)
	if err != nil {
		fmt.Fprintln(errOut, "error:", err)
		return 1
	}
	if find(entries, e.Domain) >= 0 {
		fmt.Fprintf(errOut, "error: %s is already registered. Remove it first: lipstick-client remove -d %s\n", e.Domain, e.Domain)
		return 1
	}
	if e.CAFile == "" {
		// First contact with this server: its certificate is trusted only after the operator accepts it.
		path, err := trustServerCertificate(e.ServerURL, e.Domain, filepath.Dir(registry), in, out)
		if err != nil {
			fmt.Fprintln(errOut, "error:", err)
			return 1
		}
		e.CAFile = path
	}
	if err := Save(registry, append(entries, e)); err != nil {
		fmt.Fprintln(errOut, "error: cannot write the registry (run as root?):", err)
		return 1
	}
	fmt.Fprintf(out, "registered %s. The daemon starts it within a few seconds.\n", e.Domain)
	fmt.Fprintf(out, "Check it with: lipstick-client list    logs: lipstick-client logs -d %s\n", e.Domain)
	return 0
}

func remove(registry, domain string, out, errOut io.Writer) int {
	entries, err := Load(registry)
	if err != nil {
		fmt.Fprintln(errOut, "error:", err)
		return 1
	}
	i := find(entries, domain)
	if i < 0 {
		fmt.Fprintf(errOut, "error: %s is not registered\n", domain)
		return 1
	}
	entries = append(entries[:i], entries[i+1:]...)
	if err := Save(registry, entries); err != nil {
		fmt.Fprintln(errOut, "error: cannot write the registry (run as root?):", err)
		return 1
	}
	fmt.Fprintf(out, "removed %s. The daemon stops it within a few seconds.\n", domain)
	return 0
}

func list(registry, state string, out, errOut io.Writer) int {
	entries, err := Load(registry)
	if err != nil {
		fmt.Fprintln(errOut, "error:", err)
		return 1
	}
	statuses := map[string]Status{}
	if data, err := os.ReadFile(filepath.Join(state, "status.json")); err == nil {
		var list []Status
		if json.Unmarshal(data, &list) == nil {
			for _, s := range list {
				statuses[s.Domain] = s
			}
		}
	}
	if len(entries) == 0 {
		fmt.Fprintln(out, "no domains registered. Add one with: lipstick-client add -d DOMAIN -k KEY -s https://SERVER:PORT -p HOST:PORT")
		return 0
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DOMAIN\tSTATE\tPID\tRESTARTS\tSERVER\tSERVICE")
	for _, e := range entries {
		s, ok := statuses[e.Domain]
		state := "waiting"
		pid := "-"
		restarts := "0"
		if ok {
			state = s.State
			if s.PID > 0 && s.State == "running" {
				pid = fmt.Sprint(s.PID)
			}
			restarts = fmt.Sprint(s.Restarts)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", e.Domain, state, pid, restarts, e.ServerURL, strings.Join(e.ProxyPass, " "))
	}
	tw.Flush()
	return 0
}

func logs(state, domain string, n int, out, errOut io.Writer) int {
	if domain == "" {
		fmt.Fprintln(errOut, "error: -d DOMAIN is required")
		return 2
	}
	data, err := os.ReadFile(filepath.Join(state, "logs", domain+".log"))
	if err != nil {
		fmt.Fprintf(errOut, "error: no log for %s yet: %v\n", domain, err)
		return 1
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for _, l := range lines {
		fmt.Fprintln(out, l)
	}
	return 0
}

// runDaemon runs the supervisor until it gets SIGINT or SIGTERM.
func runDaemon(registry, state string, errOut io.Writer) int {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(errOut, "error:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	d := NewDaemon(Options{Registry: registry, State: state, Self: self, Interval: 2 * time.Second})
	if err := d.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(errOut, "error:", err)
		return 1
	}
	return 0
}
