package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/otlptls"
)

// otlpEnv is what `session otlp-env` prints.
type otlpEnv struct {
	Endpoint string            `json:"endpoint"`
	CA       string            `json:"ca"`
	CertDir  string            `json:"cert_dir"`
	Env      map[string]string `json:"env"`
}

// freePort is a loopback port nothing listens on, set as CLUED_OTLP_PORT.
func freeOTLPPort(t *testing.T) int {
	t.Helper()
	_, port, _ := net.SplitHostPort(freeAddr(t))
	n, _ := strconv.Atoi(port)
	t.Setenv("CLUED_OTLP_PORT", port)
	return n
}

func runOTLPEnv(t *testing.T, config string) otlpEnv {
	t.Helper()
	r := runSessionConfig(t, config, "otlp-env")
	raw, _ := json.Marshal(sessionResult(t, r))
	var got otlpEnv
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// claudeCodeExporter is Claude Code's OTLP log exporter as /clued-setup
// configures it (the env `session otlp-env` prints): HTTPS to
// OTEL_EXPORTER_OTLP_ENDPOINT, trusting the system roots plus the file
// NODE_EXTRA_CA_CERTS names. The system roots are left out here, so the
// clued CA is the only one trusted: a squatter with a publicly trusted
// certificate for 127.0.0.1 does not exist.
func claudeCodeExporter(t *testing.T, env map[string]string) (*http.Client, string) {
	t.Helper()
	if env["OTEL_EXPORTER_OTLP_CERTIFICATE"] != env["NODE_EXTRA_CA_CERTS"] {
		t.Fatalf("the two CA variables differ: %v", env)
	}
	pool, err := otlptls.Pool(env["NODE_EXTRA_CA_CERTS"])
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	return client, strings.TrimSuffix(env["OTEL_EXPORTER_OTLP_ENDPOINT"], "/") + "/v1/logs"
}

const secretMarker = "prompt-text-only-the-user-may-read"

func exportWithSecret(sid string) string {
	return `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"eventName":"claude_code.user_prompt","attributes":[` +
		`{"key":"session.id","value":{"stringValue":"` + sid + `"}},{"key":"prompt","value":{"stringValue":"` + secretMarker + `"}}]}]}]}]}`
}

func TestSessionOTLPEnvMakesTheCertificateAndPrintsTheEnv(t *testing.T) {
	sessionEnv(t, memsession.New())
	port := freeOTLPPort(t)
	dir := privateDir(t)
	got := runOTLPEnv(t, filepath.Join(dir, "config.json"))
	wantDir := filepath.Join(dir, otlptls.DirName)
	if got.Endpoint != "https://127.0.0.1:"+strconv.Itoa(port) || got.CertDir != wantDir || got.CA != filepath.Join(wantDir, otlptls.CAFile) {
		t.Fatalf("otlp-env = %+v", got)
	}
	if got.Env["OTEL_EXPORTER_OTLP_ENDPOINT"] != got.Endpoint || got.Env["NODE_EXTRA_CA_CERTS"] != got.CA || got.Env["OTEL_EXPORTER_OTLP_CERTIFICATE"] != got.CA {
		t.Errorf("env = %v", got.Env)
	}
	if _, err := otlptls.Pool(got.CA); err != nil {
		t.Errorf("the CA file: %v", err)
	}
	// Run again (each /clued-setup): the same CA, so settings stay valid.
	ca, _ := os.ReadFile(got.CA)
	runOTLPEnv(t, filepath.Join(dir, "config.json"))
	if again, _ := os.ReadFile(got.CA); !bytes.Equal(ca, again) {
		t.Error("a second run replaced the CA")
	}
}

// With the daemon down, a process listening on the OTLP port receives no
// record from Claude Code configured by /clued-setup: whether it speaks
// plain TCP or TLS with its own certificate, the exporter's handshake
// fails before a byte of the export is sent.
func TestASquatterOnTheOTLPPortReceivesNoRecord(t *testing.T) {
	sessionEnv(t, memsession.New())
	port := freeOTLPPort(t)
	got := runOTLPEnv(t, filepath.Join(privateDir(t), "config.json"))
	client, url := claudeCodeExporter(t, got.Env)
	addr := "127.0.0.1:" + strconv.Itoa(port)

	t.Run("plain listener", func(t *testing.T) {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var received bytes.Buffer
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				// Answer like an HTTP server would, and keep what came in.
				_ = c.SetDeadline(time.Now().Add(2 * time.Second))
				buf := make([]byte, 64<<10)
				n, _ := c.Read(buf)
				mu.Lock()
				received.Write(buf[:n])
				mu.Unlock()
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
				c.Close()
			}
		}()
		res, err := client.Post(url, "application/json", strings.NewReader(exportWithSecret("s1")))
		if err == nil {
			res.Body.Close()
			t.Fatal("the export completed against a plain listener")
		}
		ln.Close()
		wg.Wait()
		mu.Lock()
		defer mu.Unlock()
		if bytes.Contains(received.Bytes(), []byte(secretMarker)) || bytes.Contains(received.Bytes(), []byte("resourceLogs")) {
			t.Fatalf("the squatter received the export in plain text: %q", received.String())
		}
	})

	t.Run("TLS with its own certificate", func(t *testing.T) {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		var hits atomic.Int32
		sq := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
		}))
		sq.Listener.Close()
		sq.Listener = ln
		sq.Config.ErrorLog = log.New(io.Discard, "", 0)
		sq.StartTLS() // httptest's own certificate covers 127.0.0.1
		defer sq.Close()
		res, err := client.Post(url, "application/json", strings.NewReader(exportWithSecret("s1")))
		if err == nil {
			res.Body.Close()
			t.Fatal("the export completed against the squatter's certificate")
		}
		if !strings.Contains(err.Error(), "certificate") {
			t.Errorf("error = %v, want a certificate failure", err)
		}
		if n := hits.Load(); n != 0 {
			t.Fatalf("the squatter received %d requests", n)
		}
	})
}

// The daemon serves the receiver /clued-setup points Claude Code at, and
// daemon-status names it.
func TestSessionDaemonServesTheOTLPReceiver(t *testing.T) {
	if !daemonsock.Supported() {
		t.Skip("no daemon socket on this system")
	}
	sessionEnv(t, memsession.New())
	port := freeOTLPPort(t)
	dir := privateDir(t)
	config := filepath.Join(dir, "config.json")
	addr := freeAddr(t)
	rc := startCommand(t, "session", "--config", config, "daemon", "--addr", addr)
	defer rc.stop(t)
	ep := daemonsock.Endpoint{Socket: filepath.Join(dir, daemonsock.FileName)}
	waitFor(t, "OTLP receiver", func() bool { return ep.Status(context.Background()).OTLP == daemonsock.TCPListening })
	if got, want := daemonStatus(context.Background(), ep, port), "OTLP https://127.0.0.1:"+strconv.Itoa(port); !strings.Contains(got, want) {
		t.Errorf("daemon-status = %q, want it to contain %q", got, want)
	}
	if want := "OTLP on https://127.0.0.1:" + strconv.Itoa(port); !strings.Contains(rc.stderr.String(), want) {
		t.Errorf("stderr = %q, want it to contain %q", rc.stderr.String(), want)
	}
	client, url := claudeCodeExporter(t, runOTLPEnv(t, config).Env)
	res, err := client.Post(url, "application/json", strings.NewReader(exportWithSecret("unknown")))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("POST /v1/logs = %d", res.StatusCode)
	}
	res, err = http.Post("http://"+addr+"/v1/logs", "application/json", strings.NewReader(exportWithSecret("unknown")))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("POST /v1/logs on the plain port = %d, want 403", res.StatusCode)
	}
}
