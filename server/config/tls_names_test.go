package config

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

// A generated certificate covers the tunnel host, so clients can verify it.
func TestSelfSignedCertificateCoversTheTunnelHost(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "c.crt"), filepath.Join(dir, "c.key")
	if err := generateSelfSigned(cert, key, []string{"connect.home.arpa", "10.0.0.5"}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cert)
	block, _ := pem.Decode(raw)
	parsed, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := parsed.VerifyHostname("connect.home.arpa"); err != nil {
		t.Fatalf("certificate does not cover the tunnel host: %v", err)
	}
	if err := parsed.VerifyHostname("localhost"); err != nil {
		t.Fatalf("certificate does not cover localhost: %v", err)
	}
}
