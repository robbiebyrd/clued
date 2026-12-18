// Package otlptls is the certificate of the daemon's OTLP receiver: the
// HTTPS address where Claude Code's own OpenTelemetry export (/v1/logs)
// arrives in local mode. Claude Code cannot post to the daemon's Unix
// socket, so the export goes over TCP, and a port is something any local
// user can bind while the daemon is down. Over TLS the exporter checks who
// answers: the receiver's certificate is signed by a CA of this user's,
// whose key stays in an owner-only folder, so a process squatting the port
// cannot complete the handshake and receives no record.
//
// Claude Code's exporter trusts that CA once it is in the system's trust
// store (`session otlp-trust`), or through NODE_EXTRA_CA_CERTS in the
// environment Claude Code starts with. NODE_EXTRA_CA_CERTS set only in
// settings.json's env block is not read for the exporter: it comes too late,
// once the runtime has loaded its certificates (tested with Claude Code
// 2.1.352), so the CA is not written there.
//
// The folder (<config dir>/otlp-tls, mode 0700) holds a per-user CA
// (ca.pem, ca-key.pem) name-constrained to localhost, 127.0.0.1 and ::1, so
// trusting it vouches for nothing but loopback, and the server certificate
// it signed (cert.pem, key.pem). Keys are 0600. Both are reused across
// restarts and renewed 30 days before they end; the CA's file keeps its
// path, so Claude Code's settings never change.
package otlptls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
)

// DirName is the certificate folder's name in the config folder.
const DirName = "otlp-tls"

// The files in the folder.
const (
	CAFile    = "ca.pem"
	CAKeyFile = "ca-key.pem"
	CertFile  = "cert.pem"
	KeyFile   = "key.pem"
	lockFile  = ".lock"
)

// DefaultPort is the receiver's default loopback port (config otlpPort).
const DefaultPort = 8087

const (
	caLifetime   = 10 * 365 * 24 * time.Hour
	leafLifetime = 365 * 24 * time.Hour
	// renewBefore is how long before its end a certificate is replaced
	// rather than reused.
	renewBefore = 30 * 24 * time.Hour
	// reloadEvery is how often a Source looks whether the files on disk
	// were replaced by another process.
	reloadEvery = time.Minute
)

// hosts are the names the certificate covers and the CA may sign for.
var (
	dnsNames = []string{"localhost"}
	ips      = []net.IP{net.IPv4(127, 0, 0, 1).To4(), net.IPv6loopback}
)

// ownedByUser reports whether a file belongs to the user this process runs
// as; a variable for tests.
var ownedByUser = ownedByCurrentUser

// Dir is the certificate folder of a config file at configPath.
func Dir(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), DirName)
}

// CAPath is the CA certificate Claude Code trusts.
func CAPath(dir string) string { return filepath.Join(dir, CAFile) }

// Endpoint is the receiver's URL for OTEL_EXPORTER_OTLP_ENDPOINT.
func Endpoint(port int) string { return "https://127.0.0.1:" + strconv.Itoa(port) }

// Env is the environment that points Claude Code's OTLP log export at the
// receiver: HTTPS to endpoint, with the CA at caPath as
// OTEL_EXPORTER_OTLP_CERTIFICATE, the OpenTelemetry variable for it (read by
// OTel's gRPC exporter). Claude Code's http/json exporter trusts the CA
// through the system's trust store instead (see the package comment), so
// NODE_EXTRA_CA_CERTS is not part of it.
func Env(endpoint, caPath string) map[string]string {
	return map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY":   "1",
		"OTEL_LOGS_EXPORTER":             "otlp",
		"OTEL_EXPORTER_OTLP_PROTOCOL":    "http/json",
		"OTEL_EXPORTER_OTLP_ENDPOINT":    endpoint,
		"OTEL_EXPORTER_OTLP_CERTIFICATE": caPath,
	}
}

// systemVerify checks a chain against the system's trust store; a
// variable for tests.
var systemVerify = func(leaf *x509.Certificate, opts x509.VerifyOptions) error {
	_, err := leaf.Verify(opts)
	return err
}

// VerifySystem reports whether the receiver's certificate in dir verifies
// for 127.0.0.1 with the system's trust store alone (Roots nil: the
// platform verifier on macOS and Windows, the system bundle on Linux),
// which is what Claude Code's exporter sees once the CA is trusted there.
func VerifySystem(dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, CertFile))
	if err != nil {
		return err
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return fmt.Errorf("%s holds no PEM certificate", filepath.Join(dir, CertFile))
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	return systemVerify(leaf, x509.VerifyOptions{
		DNSName:   "127.0.0.1",
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
}

// Bundle is the receiver's certificate and the CA that signed it.
type Bundle struct {
	Certificate tls.Certificate
	Leaf        *x509.Certificate
	CA          *x509.Certificate
}

// Ensure makes the folder dir and its certificates ready and returns them.
//
//   - dir is created 0700 when missing and tightened to 0700 when wider; a
//     symlink, a file, or a folder of another user's is refused.
//   - A file in it that is a symlink, not a regular file, or another
//     user's is refused (nothing is written through it).
//   - The CA is reused while it is valid, matches its key, is constrained
//     to the loopback names and has more than 30 days left; the server
//     certificate while the CA verifies it for every loopback name and it
//     has more than 30 days left. A key other users could read (wider than
//     0600) is never reused. Otherwise the part is generated again (a new
//     CA means a new server certificate).
//
// Concurrent callers (the daemon, `session otlp-env`) are serialized by a
// lock file in dir.
func Ensure(dir string, now time.Time) (*Bundle, error) {
	if err := prepareDir(dir); err != nil {
		return nil, err
	}
	unlock, err := lock(filepath.Join(dir, lockFile))
	if err != nil {
		return nil, fmt.Errorf("otlp certificate: %w", err)
	}
	defer unlock()

	ca, caKey, err := loadCA(dir, now)
	if err != nil {
		return nil, err
	}
	fresh := ca == nil
	if fresh {
		if ca, caKey, err = createCA(dir, now); err != nil {
			return nil, err
		}
	}
	if !fresh {
		b, err := loadLeaf(dir, ca, now)
		if err != nil {
			return nil, err
		}
		if b != nil {
			return b, nil
		}
	}
	return createLeaf(dir, ca, caKey, now)
}

// Pool is a certificate pool holding only the PEM certificates at path: the
// trust of a client that trusts the clued CA alone.
func Pool(path string) (*x509.CertPool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(raw) {
		return nil, fmt.Errorf("%s holds no PEM certificate", path)
	}
	return pool, nil
}

// Source hands the receiver's certificate to each TLS handshake, renewing
// it (Ensure) once it is inside its renewal window, and taking up within a
// minute a CA or certificate another process made again on disk (`session
// otlp-env` after the CA key was found unusable), which Claude Code then
// trusts and the old one it no longer would.
type Source struct {
	dir     string
	now     func() time.Time
	mu      sync.Mutex
	cur     *Bundle
	stamp   []os.FileInfo // ca.pem and cert.pem as cur was read
	checked time.Time     // when the files were last compared with stamp
}

// NewSource makes the certificates ready (Ensure) and returns their
// Source; now is the clock (time.Now when nil).
func NewSource(dir string, now func() time.Time) (*Source, error) {
	if now == nil {
		now = time.Now
	}
	t := now()
	b, err := Ensure(dir, t)
	if err != nil {
		return nil, err
	}
	return &Source{dir: dir, now: now, cur: b, stamp: stampFiles(dir), checked: t}, nil
}

// stampFiles is what identifies the CA and certificate files on disk.
func stampFiles(dir string) []os.FileInfo {
	var out []os.FileInfo
	for _, name := range []string{CAFile, CertFile} {
		info, _ := os.Lstat(filepath.Join(dir, name))
		out = append(out, info)
	}
	return out
}

// sameFiles reports whether two stamps name the same, unchanged files.
func sameFiles(a, b []os.FileInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] == nil || b[i] == nil {
			if a[i] != b[i] {
				return false
			}
			continue
		}
		if !os.SameFile(a[i], b[i]) || !a[i].ModTime().Equal(b[i].ModTime()) || a[i].Size() != b[i].Size() {
			return false
		}
	}
	return true
}

// TLSConfig is the receiver's server configuration: TLS 1.3 only (Claude
// Code is a Node program, which speaks it) and the certificate from
// GetCertificate.
func (s *Source) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: s.GetCertificate}
}

// GetCertificate returns the current certificate, renewed first when it is
// inside its renewal window. A renewal that fails keeps serving the old one
// until it expires.
func (s *Source) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	replaced := false
	if now.Sub(s.checked) >= reloadEvery {
		s.checked = now
		replaced = !sameFiles(s.stamp, stampFiles(s.dir))
	}
	if !replaced && now.Add(renewBefore).Before(s.cur.Leaf.NotAfter) {
		return &s.cur.Certificate, nil
	}
	b, err := Ensure(s.dir, now)
	if err != nil {
		if now.Before(s.cur.Leaf.NotAfter) {
			return &s.cur.Certificate, nil
		}
		return nil, err
	}
	s.cur, s.stamp = b, stampFiles(s.dir)
	return &s.cur.Certificate, nil
}

// prepareDir creates dir 0700 when missing and checks it: a folder of this
// user's, not a symlink, tightened to 0700.
func prepareDir(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return fmt.Errorf("otlp certificate folder: %w", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("otlp certificate folder: %w", err)
	}
	info, err := os.Lstat(dir)
	switch {
	case err != nil:
		return fmt.Errorf("otlp certificate folder: %w", err)
	case info.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("otlp certificate folder %s is a symlink; refused", dir)
	case !info.IsDir():
		return fmt.Errorf("otlp certificate folder %s is not a folder; refused", dir)
	case !ownedByUser(info):
		return fmt.Errorf("otlp certificate folder %s is not owned by this user; refused", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("otlp certificate folder: %w", err)
		}
	}
	return nil
}

// readOwn reads the file name in dir: nil without an error when it is
// missing, or when private is set and other users could read it (a key
// that may have been copied is not reused); an error when it is a
// symlink, not a regular file, or another user's.
func readOwn(dir, name string, private bool) ([]byte, error) {
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("otlp certificate: %w", err)
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, fmt.Errorf("otlp certificate file %s is a symlink; refused", path)
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("otlp certificate file %s is not a regular file; refused", path)
	case !ownedByUser(info):
		return nil, fmt.Errorf("otlp certificate file %s is not owned by this user; refused", path)
	case private && info.Mode().Perm()&0o077 != 0 && modesApply():
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("otlp certificate: %w", err)
	}
	return raw, nil
}

func parseCert(raw []byte) *x509.Certificate {
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return cert
}

func parseKey(raw []byte) *ecdsa.PrivateKey {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil
	}
	return key
}

// usable reports whether cert is valid at now and stays so past the
// renewal window.
func usable(cert *x509.Certificate, now time.Time) bool {
	return !now.Before(cert.NotBefore) && now.Add(renewBefore).Before(cert.NotAfter)
}

// loadCA returns the CA and its key when they can be reused, nil when they
// must be made again.
func loadCA(dir string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certRaw, err := readOwn(dir, CAFile, false)
	if err != nil {
		return nil, nil, err
	}
	keyRaw, err := readOwn(dir, CAKeyFile, true)
	if err != nil || certRaw == nil || keyRaw == nil {
		return nil, nil, err
	}
	cert, key := parseCert(certRaw), parseKey(keyRaw)
	if cert == nil || key == nil || !cert.IsCA || !key.PublicKey.Equal(cert.PublicKey) || !usable(cert, now) ||
		!cert.PermittedDNSDomainsCritical || !slices.Equal(cert.PermittedDNSDomains, dnsNames) || !loopbackRanges(cert.PermittedIPRanges) {
		return nil, nil, nil
	}
	return cert, key, nil
}

// loopbackRanges reports whether ranges are exactly the loopback
// addresses, each a single address.
func loopbackRanges(ranges []*net.IPNet) bool {
	if len(ranges) != len(ips) {
		return false
	}
	for i, r := range ranges {
		ones, bits := r.Mask.Size()
		if !r.IP.Equal(ips[i]) || ones != bits || bits != len(ips[i])*8 {
			return false
		}
	}
	return true
}

// loadLeaf returns the server certificate when it can be reused with ca,
// nil when it must be made again.
func loadLeaf(dir string, ca *x509.Certificate, now time.Time) (*Bundle, error) {
	certRaw, err := readOwn(dir, CertFile, false)
	if err != nil {
		return nil, err
	}
	keyRaw, err := readOwn(dir, KeyFile, true)
	if err != nil || certRaw == nil || keyRaw == nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(certRaw, keyRaw)
	if err != nil {
		return nil, nil
	}
	leaf := pair.Leaf
	if leaf == nil {
		if leaf, err = x509.ParseCertificate(pair.Certificate[0]); err != nil {
			return nil, nil
		}
	}
	if !usable(leaf, now) {
		return nil, nil
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	for _, host := range append(slices.Clone(dnsNames), "127.0.0.1", "::1") {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: host, CurrentTime: now}); err != nil {
			return nil, nil
		}
	}
	pair.Leaf = leaf
	return &Bundle{Certificate: pair, Leaf: leaf, CA: ca}, nil
}

// createCA makes a CA that may sign for the loopback names only and writes
// it with its key.
func createCA(dir string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("otlp certificate: generate CA key: %w", err)
	}
	var ranges []*net.IPNet
	for _, ip := range ips {
		bits := len(ip) * 8
		ranges = append(ranges, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	host, _ := os.Hostname()
	template := &x509.Certificate{
		SerialNumber:                serial(),
		Subject:                     pkix.Name{CommonName: "clued local OTLP receiver CA (" + host + ")", Organization: []string{"clued"}},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.Add(caLifetime),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         dnsNames,
		PermittedIPRanges:           ranges,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("otlp certificate: create CA: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	// The key first: a CA certificate without its key is never reused.
	if err := writeFile(dir, CAKeyFile, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}, 0o600); err != nil {
		return nil, nil, err
	}
	if err := writeFile(dir, CAFile, &pem.Block{Type: "CERTIFICATE", Bytes: der}, 0o644); err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

// createLeaf makes the server certificate for the loopback names, signed
// by ca, and writes it with its key.
func createLeaf(dir string, ca *x509.Certificate, caKey *ecdsa.PrivateKey, now time.Time) (*Bundle, error) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("otlp certificate: generate server key: %w", err)
	}
	notAfter := now.Add(leafLifetime)
	if notAfter.After(ca.NotAfter) {
		notAfter = ca.NotAfter
	}
	template := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: "clued local OTLP receiver", Organization: []string{"clued"}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("otlp certificate: create server certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := writeFile(dir, KeyFile, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}, 0o600); err != nil {
		return nil, err
	}
	if err := writeFile(dir, CertFile, &pem.Block{Type: "CERTIFICATE", Bytes: der}, 0o644); err != nil {
		return nil, err
	}
	pair := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	return &Bundle{Certificate: pair, Leaf: leaf, CA: ca}, nil
}

// writeFile writes block to name in dir through a new temporary file
// (created 0600, so a key is never wider for a moment) renamed over the
// old one: a symlink in its place is replaced, never followed.
func writeFile(dir, name string, block *pem.Block, mode os.FileMode) error {
	tmp, err := os.CreateTemp(dir, "."+name+".tmp-*")
	if err != nil {
		return fmt.Errorf("otlp certificate: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(pem.EncodeToMemory(block)); err != nil {
		tmp.Close()
		return fmt.Errorf("otlp certificate: %w", err)
	}
	if err := tmp.Chmod(mode); err != nil && modesApply() {
		tmp.Close()
		return fmt.Errorf("otlp certificate: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("otlp certificate: %w", err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("otlp certificate: %w", err)
	}
	return nil
}

// serial returns a random 128-bit certificate serial number.
func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return big.NewInt(time.Now().UnixNano())
	}
	return n
}
