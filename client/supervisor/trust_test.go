package supervisor

import (
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withoutTerminalCheck lets a test answer from a string instead of a terminal.
func withoutTerminalCheck(t *testing.T) {
	t.Helper()
	old := requireTerminal
	requireTerminal = false
	t.Cleanup(func() { requireTerminal = old })
}

func TestTrustSavesTheCertificateWhenAccepted(t *testing.T) {
	withoutTerminalCheck(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	dir := t.TempDir()
	var out strings.Builder

	path, err := trustServerCertificate(srv.URL, "app.localhost", dir, strings.NewReader("y\n"), &out)
	if err != nil {
		t.Fatalf("accepted certificate was not saved: %v", err)
	}
	if want := filepath.Join(dir, "ca-app.localhost.pem"); path != want {
		t.Fatalf("saved to %q, want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		t.Fatal("saved file is not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !cert.Equal(srv.Certificate()) {
		t.Fatal("saved certificate is not the server's certificate")
	}
	if !strings.Contains(out.String(), fingerprint(srv.Certificate())) {
		t.Fatal("the fingerprint was not shown to the operator")
	}
}

func TestTrustSavesNothingWithoutAYes(t *testing.T) {
	withoutTerminalCheck(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	dir := t.TempDir()

	for _, answer := range []string{"n\n", "\n", "sure\n"} {
		if _, err := trustServerCertificate(srv.URL, "app.localhost", dir, strings.NewReader(answer), &strings.Builder{}); err == nil {
			t.Fatalf("answer %q was accepted", answer)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files were written without acceptance: %v", entries)
	}
}

func TestTrustNeedsATerminalWhenNotForced(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	dir := t.TempDir()

	// A string is not a terminal: the question is refused, and no answer is read.
	_, err := trustServerCertificate(srv.URL, "app.localhost", dir, strings.NewReader("y\n"), &strings.Builder{})
	if err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("expected a terminal error, got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal("a file was written without a terminal")
	}
}
