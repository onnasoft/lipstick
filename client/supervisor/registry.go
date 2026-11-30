// Package supervisor runs one lipstick client process per registered domain, the way a process
// manager does: `lipstick-client add` registers a domain, `remove` unregisters it, `list` shows
// the state, and the daemon keeps every registered domain connected.
package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DefaultRegistry and DefaultState are where the installed client keeps its state.
const (
	DefaultRegistry = "/etc/lipstick-client/domains.json"
	DefaultState    = "/var/lib/lipstick-client"
	serviceGroup    = "lipstick-client"
)

// Entry is one registered domain: the key the server gave it and the local services it exposes.
type Entry struct {
	Domain    string   `json:"domain"`
	APISecret string   `json:"api_secret"`
	ServerURL string   `json:"server_url"`
	ProxyPass []string `json:"proxy_pass"`
	CAFile    string   `json:"ca_file,omitempty"`
}

var hostPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Validate checks an entry before it is registered. The domain name is also the name of the
// files the daemon writes for it, so it must be a plain host name.
func (e Entry) Validate() error {
	if e.Domain == "" || len(e.Domain) > 253 || !hostPattern.MatchString(e.Domain) {
		return fmt.Errorf("domain %q is not a host name (lowercase letters, digits and hyphens)", e.Domain)
	}
	if e.APISecret == "" {
		return errors.New("the key (-k) is required")
	}
	u, err := url.Parse(e.ServerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("server URL %q must start with https:// and name a host", e.ServerURL)
	}
	if len(e.ProxyPass) == 0 {
		return errors.New("at least one local service is required (-p host:port)")
	}
	for _, target := range e.ProxyPass {
		if _, port, err := splitHostPort(target); err != nil || port == "" {
			return fmt.Errorf("local service %q must be host:port", target)
		}
	}
	if e.CAFile != "" && !filepath.IsAbs(e.CAFile) {
		return fmt.Errorf("the CA file %q must be an absolute path", e.CAFile)
	}
	return nil
}

func splitHostPort(s string) (string, string, error) {
	i := strings.LastIndex(s, ":")
	if i <= 0 || i == len(s)-1 {
		return "", "", errors.New("no port")
	}
	if _, err := strconv.Atoi(s[i+1:]); err != nil {
		return "", "", errors.New("port is not a number")
	}
	return s[:i], s[i+1:], nil
}

// Load reads the registry. A missing file is an empty registry.
func Load(path string) ([]Entry, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []Entry
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("registry %s is not valid: %w", path, err)
	}
	return entries, nil
}

// Save writes the registry atomically, sorted by domain. The file holds keys: it is readable by
// root and the service group only.
func Save(path string, entries []Entry) error {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Domain < entries[j].Domain })
	if entries == nil {
		entries = []Entry{}
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".domains-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o640); err != nil {
		return err
	}
	chownToServiceGroup(tmp.Name())
	return os.Rename(tmp.Name(), path)
}

// chownToServiceGroup gives the file to the service group, when that group exists. Without it the
// daemon, which runs as the service user, could not read a registry written by root.
func chownToServiceGroup(path string) {
	g, err := user.LookupGroup(serviceGroup)
	if err != nil {
		return
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return
	}
	os.Chown(path, -1, gid)
}

// find returns the index of the domain in entries, or -1.
func find(entries []Entry, domain string) int {
	for i, e := range entries {
		if e.Domain == domain {
			return i
		}
	}
	return -1
}
