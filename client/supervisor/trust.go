package supervisor

import (
	"bufio"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// requireTerminal makes the acceptance be typed in a terminal. Tests turn it off.
var requireTerminal = true

// presentedServerCertificate connects once to host and returns the certificate the server
// presents, the last one of its chain (the root when the chain has more than one). It does not
// check the certificate: the connection only reads it, so the operator can see it and decide.
// Nothing is sent on it. It is the only connection of the client that skips verification, and
// it happens once, when a domain is added without -ca.
func presentedServerCertificate(host string) (*x509.Certificate, error) {
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", host, &tls.Config{
		InsecureSkipVerify: true, // read-only, see above; verified by the operator, then pinned
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", host, err)
	}
	defer conn.Close()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return nil, fmt.Errorf("%s did not present a certificate", host)
	}
	return certs[len(certs)-1], nil
}

// fingerprint is the SHA-256 of the certificate, as pairs of hex digits.
func fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := make([]string, 0, len(h)/2)
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ":")
}

// certificateNames lists the DNS names and IP addresses the certificate is valid for.
func certificateNames(cert *x509.Certificate) []string {
	var names []string
	names = append(names, cert.DNSNames...)
	for _, ip := range cert.IPAddresses {
		names = append(names, ip.String())
	}
	if len(names) == 0 {
		names = []string{"(none)"}
	}
	return names
}

// interactive reports whether the answer can come from a person at a terminal.
func interactive(in io.Reader) bool {
	if !requireTerminal {
		return true
	}
	f, ok := in.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// trustServerCertificate shows the server's certificate, asks the operator to accept it, and
// saves it as the CA of the domain. It returns the path of the saved file. Once saved, every
// connection of the domain verifies against it. Nothing is saved without a yes.
func trustServerCertificate(serverURL, domain, dir string, in io.Reader, out io.Writer) (string, error) {
	u, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "443")
	}
	cert, err := presentedServerCertificate(host)
	if err != nil {
		return "", err
	}

	fmt.Fprintln(out, "The server presents this certificate:")
	fmt.Fprintf(out, "  subject:     %s\n", cert.Subject)
	fmt.Fprintf(out, "  names:       %s\n", strings.Join(certificateNames(cert), ", "))
	fmt.Fprintf(out, "  expires:     %s\n", cert.NotAfter.UTC().Format(time.RFC3339))
	fmt.Fprintf(out, "  fingerprint: %s\n", fingerprint(cert))
	fmt.Fprintln(out, "Check the fingerprint against the server's own certificate before you accept it:")
	fmt.Fprintln(out, "  openssl x509 -noout -fingerprint -sha256 -in /etc/lipstick/certs/server.crt")
	fmt.Fprintln(out, "Until you check it, anyone who answers at this address could be presenting this certificate.")

	if !interactive(in) {
		return "", errors.New("the certificate must be accepted in a terminal; or pass -ca with the certificate file")
	}
	fmt.Fprint(out, "Accept this certificate? [y/N]: ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
	default:
		return "", errors.New("certificate not accepted: nothing was registered")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("cannot create %s: %w", dir, err)
	}
	path := filepath.Join(dir, "ca-"+domain+".pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("cannot save the certificate to %s: %w", path, err)
	}
	fmt.Fprintf(out, "Certificate saved to %s.\n", path)
	return path, nil
}
