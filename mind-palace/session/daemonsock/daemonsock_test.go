//go:build unix

package daemonsock_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
)

// staleSocket leaves a socket file at path that nothing answers on.
func staleSocket(t *testing.T, path string) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
}

func TestCheckSocket(t *testing.T) {
	dir := socktest.Dir(t)
	sock := filepath.Join(dir, "ok.sock")
	staleSocket(t, sock)
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.sock")
	if err := os.Symlink(sock, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path, want string
		down             bool
	}{
		{"missing", filepath.Join(dir, "none.sock"), "", true},
		{"socket", sock, "", false},
		{"symlink", link, "is a symlink", false},
		{"regular file", file, "is not a socket", false},
		{"folder", dir, "is not a socket", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := daemonsock.CheckSocket(tc.path)
			switch {
			case tc.down:
				if !errors.Is(err, daemonsock.ErrDown) {
					t.Errorf("err = %v, want ErrDown", err)
				}
			case tc.want == "":
				if err != nil {
					t.Errorf("err = %v", err)
				}
			case err == nil || !strings.Contains(err.Error(), tc.want):
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCheckPathLength(t *testing.T) {
	limit := daemonsock.MaxPathBytes()
	want := 103
	if runtime.GOOS == "linux" {
		want = 107
	}
	if limit != want {
		t.Errorf("MaxPathBytes = %d, want %d", limit, want)
	}
	if err := daemonsock.CheckPathLength("/" + strings.Repeat("a", limit-1)); err != nil {
		t.Errorf("a path of the limit: %v", err)
	}
	err := daemonsock.CheckPathLength("/" + strings.Repeat("a", limit))
	if err == nil || !strings.Contains(err.Error(), "CLUED_SOCKET_PATH") || !strings.Contains(err.Error(), "socketPath") {
		t.Errorf("a path past the limit: %v", err)
	}
}

// Off Windows, Client never falls back to TCP: no socket configured is an
// error, a missing socket is ErrDown at the request, and a process on the
// port receives nothing.
func TestClientFailsClosed(t *testing.T) {
	var hits atomic.Int32
	squatter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer squatter.Close()
	port := squatter.Listener.Addr().(*net.TCPAddr).Port

	if _, _, err := (daemonsock.Endpoint{Port: port}).Client(time.Second); err == nil {
		t.Error("an endpoint without a socket gave a client")
	}
	ep := daemonsock.Endpoint{Socket: filepath.Join(socktest.Dir(t), daemonsock.FileName), Port: port}
	if ep.TCP() {
		t.Fatal("TCP() on a system with the socket")
	}
	client, base, err := ep.Client(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if base != "http://"+daemonsock.SocketHost {
		t.Errorf("base = %q", base)
	}
	if _, err := client.Post(base+"/event", "application/json", strings.NewReader("{}")); !errors.Is(err, daemonsock.ErrDown) {
		t.Errorf("post with no socket = %v, want ErrDown", err)
	}
	if ep.Healthy(context.Background()) {
		t.Error("healthy with no socket")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the process on the port received %d requests", n)
	}
}

// Health reads the daemon's TCP state header.
func TestHealth(t *testing.T) {
	for _, state := range []string{daemonsock.TCPListening, daemonsock.TCPUnavailable, ""} {
		sock := socktest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/health" {
				http.NotFound(w, r)
				return
			}
			if state != "" {
				w.Header().Set(daemonsock.TCPHeader, state)
			}
		}))
		ok, tcp := daemonsock.Endpoint{Socket: sock}.Health(context.Background())
		if !ok || tcp != state {
			t.Errorf("Health = %v %q, want true %q", ok, tcp, state)
		}
	}
	sock := socktest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	if (daemonsock.Endpoint{Socket: sock}).Healthy(context.Background()) {
		t.Error("a 503 counted as healthy")
	}
}
