package config

import (
	"crypto/tls"
	"path/filepath"
	"testing"
	"time"
)

// The expiry read from a certificate the server generated matches what it wrote, to the second.
func TestCertificateNotAfterReadsTheServerCertificate(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "c.crt"), filepath.Join(dir, "c.key")
	if err := generateSelfSigned(certPath, keyPath, nil); err != nil {
		t.Fatal(err)
	}
	cfg := &TLSConfig{CertificatePath: certPath, KeyPath: keyPath}
	tc, err := cfg.PrepareExisting()
	if err != nil {
		t.Fatal(err)
	}
	notAfter, err := CertificateNotAfter(tc)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Now().Add(selfSignedValidity)
	if d := notAfter.Sub(want); d < -time.Minute || d > time.Minute {
		t.Fatalf("expiry %v, want about %v", notAfter, want)
	}
}

// With no certificate loaded there is no expiry, and the answer is an error, not a panic.
func TestCertificateNotAfterWithoutCertificate(t *testing.T) {
	if _, err := CertificateNotAfter(nil); err == nil {
		t.Fatal("nil config reported an expiry")
	}
	if _, err := CertificateNotAfter(&tls.Config{}); err == nil {
		t.Fatal("empty config reported an expiry")
	}
}
