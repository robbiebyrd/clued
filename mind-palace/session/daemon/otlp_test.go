//go:build unix

package daemon

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/otlptls"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// otlpExport is one api_request record of session sid, as Claude Code
// exports it.
func otlpExport(sid string) string {
	return `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"eventName":"claude_code.api_request","timeUnixNano":"1760436000000000000","attributes":[` +
		`{"key":"session.id","value":{"stringValue":"` + sid + `"}},{"key":"model","value":{"stringValue":"claude-opus-5-5"}},` +
		`{"key":"input_tokens","value":{"stringValue":"10"}},{"key":"output_tokens","value":{"stringValue":"4"}},{"key":"cost_usd","value":{"stringValue":"0.25"}}]}]}]}]}`
}

// otlpDaemon is socketDaemon with the OTLP receiver on a free loopback
// address and its certificates under a fresh folder; it returns the
// receiver's address and the client Claude Code is, trusting the clued CA
// alone. The certificates are made when Run starts.
func otlpDaemon(t *testing.T) (*Daemon, string, *syncBuffer) {
	t.Helper()
	d, _, _ := socketDaemon(t)
	logs := &syncBuffer{}
	d.log = slog.New(slog.NewTextHandler(logs, nil))
	d.opts.OTLPAddr = freeAddr(t)
	d.opts.OTLPCertDir = filepath.Join(filepath.Dir(d.opts.Socket), otlptls.DirName)
	return d, d.opts.OTLPAddr, logs
}

// exporter is an HTTPS client that trusts only the CA in dir.
func exporter(t *testing.T, dir string) *http.Client {
	t.Helper()
	pool, err := otlptls.Pool(otlptls.CAPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
}

func otlpState(sock string) string {
	return daemonsock.Endpoint{Socket: sock}.Status(context.Background()).OTLP
}

// Claude Code's export arrives over TLS on the receiver's own port, is
// stored for the daemon's sessions and summed by get_session_context; the
// plain port refuses it, so a stale setting fails where the user can see
// it instead of going to whoever holds that port.
func TestRunServesOTLPOverTLSOnItsOwnPort(t *testing.T) {
	d, otlpAddr, logs := otlpDaemon(t)
	addr := freeAddr(t)
	cancel, done := startRun(t, d, addr)
	defer func() { cancel(); <-done }()
	waitSocket(t, d.opts.Socket)
	eventually(t, "the OTLP receiver", func() bool { return otlpState(d.opts.Socket) == daemonsock.TCPListening })

	if code, body := doReq(t, socketClient(d.opts.Socket), http.MethodPost, "http://daemon/event", `{"session_id":"otel-tls","hook_event_name":"UserPromptSubmit","cwd":"/tmp"}`, nil); code != http.StatusOK {
		t.Fatalf("POST /event = %d %s", code, body)
	}
	eventually(t, "session doc", func() bool { return sessionDoc(d.opts.Store, "otel-tls") != nil })

	client := exporter(t, d.opts.OTLPCertDir)
	if code, body := doReq(t, client, http.MethodPost, "https://"+otlpAddr+"/v1/logs", otlpExport("otel-tls"), nil); code != http.StatusOK {
		t.Fatalf("POST /v1/logs over TLS = %d %s", code, body)
	}
	if code, _ := doReq(t, client, http.MethodPost, "https://"+otlpAddr+"/v1/metrics", `{"resourceMetrics":[]}`, nil); code != http.StatusOK {
		t.Errorf("POST /v1/metrics over TLS = %d", code)
	}
	for _, path := range []string{"/event", "/health", PathWS, PathPublish} {
		if code, _ := doReq(t, client, http.MethodPost, "https://"+otlpAddr+path, `{}`, nil); code != http.StatusNotFound {
			t.Errorf("POST %s on the OTLP port = %d, want 404", path, code)
		}
	}
	svc := &query.Service{Store: d.opts.Store, AccountID: testAccount}
	c, err := svc.SessionContext(context.Background(), "otel-tls")
	if err != nil {
		t.Fatal(err)
	}
	if c.Telemetry == nil || c.Telemetry.APIRequests != 1 || c.Telemetry.InputTokens != 10 || c.Telemetry.CostUSD != 0.25 {
		t.Fatalf("get_session_context telemetry = %+v, want the request received over TLS", c.Telemetry)
	}

	code, body := doReq(t, http.DefaultClient, http.MethodPost, "http://"+addr+"/v1/logs", otlpExport("otel-tls"), nil)
	if code != http.StatusForbidden || !strings.Contains(body, "https://"+otlpAddr) {
		t.Errorf("POST /v1/logs on the plain port = %d %s, want 403 naming the HTTPS receiver", code, body)
	}
	if !strings.Contains(logs.String(), "plain HTTP") {
		t.Errorf("the refused plain export was not logged:\n%s", logs.String())
	}
	// A client that does not trust the clued CA (system roots) is refused.
	if _, err := http.Post("https://"+otlpAddr+"/v1/logs", "application/json", strings.NewReader(otlpExport("otel-tls"))); err == nil {
		t.Error("a client without the clued CA completed the handshake")
	}
	if info, err := os.Stat(filepath.Join(d.opts.OTLPCertDir, otlptls.KeyFile)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("key file: %v %v", info, err)
	}
}

// A process holding the OTLP port does not stop the daemon: capture goes
// on, GET /health says the receiver is unavailable, and the port is tried
// again until it is free.
func TestRunRetriesAHeldOTLPPort(t *testing.T) {
	d, otlpAddr, logs := otlpDaemon(t)
	d.opts.TCPRetry = 20 * time.Millisecond
	squatter, err := net.Listen("tcp", otlpAddr)
	if err != nil {
		t.Fatal(err)
	}
	cancel, done := startRun(t, d, freeAddr(t))
	defer func() { cancel(); <-done }()
	waitSocket(t, d.opts.Socket)
	eventually(t, "the receiver reported unavailable", func() bool { return otlpState(d.opts.Socket) == daemonsock.TCPUnavailable })
	if code, _ := doReq(t, socketClient(d.opts.Socket), http.MethodPost, "http://daemon/event", `{"session_id":"held","hook_event_name":"Stop"}`, nil); code != http.StatusOK {
		t.Fatalf("capture stopped while the OTLP port was held: %d", code)
	}
	if !strings.Contains(logs.String(), "OTLP receiver") {
		t.Errorf("no warning logged:\n%s", logs.String())
	}
	squatter.Close()
	eventually(t, "the receiver listening", func() bool { return otlpState(d.opts.Socket) == daemonsock.TCPListening })
	if code, _ := doReq(t, exporter(t, d.opts.OTLPCertDir), http.MethodPost, "https://"+otlpAddr+"/v1/metrics", `{"resourceMetrics":[]}`, nil); code != http.StatusOK {
		t.Errorf("POST /v1/metrics after the retry = %d", code)
	}
}

// A certificate folder that cannot be used (here a symlink) turns the
// receiver off, never capture, and the plain port still refuses OTLP.
func TestRunWithoutAUsableCertificateServesNoOTLP(t *testing.T) {
	d, otlpAddr, logs := otlpDaemon(t)
	if err := os.MkdirAll(filepath.Dir(d.opts.OTLPCertDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), d.opts.OTLPCertDir); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr(t)
	cancel, done := startRun(t, d, addr)
	defer func() { cancel(); <-done }()
	waitSocket(t, d.opts.Socket)
	eventually(t, "the receiver reported off", func() bool { return otlpState(d.opts.Socket) == daemonsock.OTLPOff })
	if !strings.Contains(logs.String(), "symlink") {
		t.Errorf("the certificate error was not logged:\n%s", logs.String())
	}
	if addrIsKept {
		if conn, err := net.DialTimeout("tcp", otlpAddr, 200*time.Millisecond); err == nil {
			conn.Close()
			t.Error("the daemon listens on the OTLP port without a certificate")
		}
	}
	if code, _ := doReq(t, http.DefaultClient, http.MethodPost, "http://"+addr+"/v1/logs", otlpExport("x"), nil); code != http.StatusForbidden {
		t.Errorf("POST /v1/logs on the plain port = %d, want 403", code)
	}
}
