package otlptls

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

func certDir(t *testing.T) string {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "clued")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(parent, DirName)
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func verifies(b *Bundle, host string, at time.Time) error {
	pool := x509.NewCertPool()
	pool.AddCert(b.CA)
	_, err := b.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: host, CurrentTime: at})
	return err
}

func TestEnsureCreatesAPrivateCAAndServerCertificate(t *testing.T) {
	dir := certDir(t)
	b, err := Ensure(dir, t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"127.0.0.1", "localhost", "::1"} {
		if err := verifies(b, host, t0); err != nil {
			t.Errorf("the certificate does not verify for %s: %v", host, err)
		}
	}
	if err := verifies(b, "example.com", t0); err == nil {
		t.Error("the certificate verifies for example.com")
	}
	if !b.CA.PermittedDNSDomainsCritical || len(b.CA.PermittedDNSDomains) != 1 || b.CA.PermittedDNSDomains[0] != "localhost" || len(b.CA.PermittedIPRanges) != 2 {
		t.Errorf("the CA is not constrained to the loopback names: %v %v", b.CA.PermittedDNSDomains, b.CA.PermittedIPRanges)
	}
	if got := read(t, CAPath(dir)); !bytes.Contains(got, []byte("BEGIN CERTIFICATE")) {
		t.Errorf("ca.pem: %s", got)
	}
	if runtime.GOOS == "windows" {
		return
	}
	modes := map[string]os.FileMode{CAKeyFile: 0o600, KeyFile: 0o600}
	for name, want := range modes {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %#o, want %#o", name, got, want)
		}
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("the folder has mode %#o, want 0700", info.Mode().Perm())
	}
}

func TestEnsureReusesTheCertificatesAcrossRestarts(t *testing.T) {
	dir := certDir(t)
	first, err := Ensure(dir, t0)
	if err != nil {
		t.Fatal(err)
	}
	ca, key := read(t, CAPath(dir)), read(t, filepath.Join(dir, KeyFile))
	second, err := Ensure(dir, t0.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !first.Leaf.Equal(second.Leaf) || !first.CA.Equal(second.CA) {
		t.Error("a restart made new certificates")
	}
	if !bytes.Equal(ca, read(t, CAPath(dir))) || !bytes.Equal(key, read(t, filepath.Join(dir, KeyFile))) {
		t.Error("a restart rewrote the files")
	}
}

func TestEnsureRenewsTheServerCertificateBeforeItExpires(t *testing.T) {
	dir := certDir(t)
	first, err := Ensure(dir, t0)
	if err != nil {
		t.Fatal(err)
	}
	later := first.Leaf.NotAfter.Add(-renewBefore + time.Hour)
	second, err := Ensure(dir, later)
	if err != nil {
		t.Fatal(err)
	}
	if first.Leaf.Equal(second.Leaf) {
		t.Fatal("the server certificate was kept inside its renewal window")
	}
	if !first.CA.Equal(second.CA) {
		t.Error("renewing the server certificate replaced the CA Claude Code trusts")
	}
	if err := verifies(second, "127.0.0.1", later); err != nil {
		t.Error(err)
	}
}

func TestEnsureRenewsTheCABeforeItExpires(t *testing.T) {
	dir := certDir(t)
	first, err := Ensure(dir, t0)
	if err != nil {
		t.Fatal(err)
	}
	later := first.CA.NotAfter.Add(-renewBefore + time.Hour)
	second, err := Ensure(dir, later)
	if err != nil {
		t.Fatal(err)
	}
	if first.CA.Equal(second.CA) || first.Leaf.Equal(second.Leaf) {
		t.Fatal("the CA was kept inside its renewal window")
	}
	if err := verifies(second, "127.0.0.1", later); err != nil {
		t.Error(err)
	}
}

func TestEnsureReplacesAKeyOthersCouldRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no file modes")
	}
	for _, name := range []string{KeyFile, CAKeyFile} {
		t.Run(name, func(t *testing.T) {
			dir := certDir(t)
			first, err := Ensure(dir, t0)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(dir, name), 0o644); err != nil {
				t.Fatal(err)
			}
			second, err := Ensure(dir, t0)
			if err != nil {
				t.Fatal(err)
			}
			if first.Leaf.Equal(second.Leaf) {
				t.Error("a key other users could read was kept")
			}
			if name == CAKeyFile && first.CA.Equal(second.CA) {
				t.Error("a CA key other users could read was kept")
			}
			if info, _ := os.Stat(filepath.Join(dir, name)); info.Mode().Perm() != 0o600 {
				t.Errorf("%s has mode %#o after the renewal", name, info.Mode().Perm())
			}
		})
	}
}

func TestEnsureTightensItsFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no file modes")
	}
	dir := certDir(t)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(dir, t0); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("the folder has mode %#o, want 0700", info.Mode().Perm())
	}
}

func TestEnsureRefusesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	t.Run("folder", func(t *testing.T) {
		dir := certDir(t)
		elsewhere := t.TempDir()
		if err := os.Symlink(elsewhere, dir); err != nil {
			t.Fatal(err)
		}
		if _, err := Ensure(dir, t0); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("Ensure through a symlinked folder: %v", err)
		}
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Errorf("files were written through the symlink: %v", entries)
		}
	})
	for _, name := range []string{CAFile, CAKeyFile, CertFile, KeyFile} {
		t.Run(name, func(t *testing.T) {
			dir := certDir(t)
			if _, err := Ensure(dir, t0); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, read(t, filepath.Join(dir, name)), 0o600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, name)
			os.Remove(path)
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			if _, err := Ensure(dir, t0); err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("Ensure with %s a symlink: %v", name, err)
			}
		})
	}
}

func TestEnsureRefusesAnotherUsersFiles(t *testing.T) {
	defer func(f func(os.FileInfo) bool) { ownedByUser = f }(ownedByUser)
	dir := certDir(t)
	if _, err := Ensure(dir, t0); err != nil {
		t.Fatal(err)
	}
	ownedByUser = func(info os.FileInfo) bool { return info.Name() != KeyFile }
	if _, err := Ensure(dir, t0); err == nil || !strings.Contains(err.Error(), "not owned") {
		t.Fatalf("Ensure with another user's key: %v", err)
	}
	ownedByUser = func(info os.FileInfo) bool { return info.Name() != DirName }
	if _, err := Ensure(dir, t0); err == nil || !strings.Contains(err.Error(), "not owned") {
		t.Fatalf("Ensure with another user's folder: %v", err)
	}
}

func TestSourceServesTheCertificateAndRenewsIt(t *testing.T) {
	dir := certDir(t)
	now := t0
	src, err := NewSource(dir, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	cfg := src.TLSConfig()
	if cfg.MinVersion < tls.VersionTLS13 {
		t.Errorf("MinVersion %x", cfg.MinVersion)
	}
	first, err := cfg.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatal(err)
	}
	again, _ := cfg.GetCertificate(&tls.ClientHelloInfo{})
	if first.Leaf == nil || !first.Leaf.Equal(again.Leaf) {
		t.Fatal("the certificate changed between handshakes")
	}
	now = first.Leaf.NotAfter.Add(-renewBefore + time.Hour)
	renewed, err := cfg.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Leaf.Equal(first.Leaf) {
		t.Error("a certificate inside its renewal window was served")
	}
}

func TestEnvPointsClaudeCodeAtTheReceiverAndItsCA(t *testing.T) {
	env := Env(Endpoint(8087), "/home/u/.claude/plugins/data/clued/otlp-tls/ca.pem")
	want := map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY":   "1",
		"OTEL_LOGS_EXPORTER":             "otlp",
		"OTEL_EXPORTER_OTLP_PROTOCOL":    "http/json",
		"OTEL_EXPORTER_OTLP_ENDPOINT":    "https://127.0.0.1:8087",
		"OTEL_EXPORTER_OTLP_CERTIFICATE": "/home/u/.claude/plugins/data/clued/otlp-tls/ca.pem",
		"NODE_EXTRA_CA_CERTS":            "/home/u/.claude/plugins/data/clued/otlp-tls/ca.pem",
	}
	if len(env) != len(want) {
		t.Errorf("env has %d keys, want %d: %v", len(env), len(want), env)
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
}

// The receiver's certificate is what a client that trusts only the clued
// CA accepts, and a server without the key is refused.
func TestOnlyTheKeyHolderCompletesTheHandshake(t *testing.T) {
	dir := certDir(t)
	src, err := NewSource(dir, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := Pool(CAPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	serve := func(cfg *tls.Config) string {
		ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_ = c.(*tls.Conn).Handshake()
				c.Close()
			}
		}()
		return ln.Addr().String()
	}
	client := &tls.Config{RootCAs: pool, ServerName: "127.0.0.1"}
	if c, err := tls.Dial("tcp", serve(src.TLSConfig()), client); err != nil {
		t.Fatalf("the receiver's handshake: %v", err)
	} else {
		c.Close()
	}
	// Another CA made the same way: a squatter's own certificate for 127.0.0.1.
	other, err := Ensure(certDir(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	squatter := &tls.Config{Certificates: []tls.Certificate{other.Certificate}}
	c, err := tls.Dial("tcp", serve(squatter), client)
	if err == nil {
		c.Close()
		t.Fatal("a server with another CA's certificate completed the handshake")
	}
	var unknown x509.UnknownAuthorityError
	if !errors.As(err, &unknown) {
		t.Errorf("handshake error %v, want an unknown authority", err)
	}
}
