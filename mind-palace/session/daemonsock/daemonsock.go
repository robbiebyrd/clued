// Package daemonsock is how local clients reach the clued daemon: over the
// Unix socket in the owner-only config folder (<config dir>/daemon.sock) on
// every system but Windows, where the daemon's TCP port on 127.0.0.1 is
// used. Capture data (hook events, published event batches) never goes to
// the TCP port where a socket is used: another local user can bind the port
// while the daemon is down, never the socket inside the user's 0700 folder.
package daemonsock

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"time"
)

// FileName is the socket's name in the config folder.
const FileName = "daemon.sock"

// SocketHost is the host name of the URLs a socket client builds; the
// request goes to the socket whatever it says.
const SocketHost = "daemon"

// TCPHeader is the header of the daemon's GET /health answer that says
// whether its TCP port is served: "listening", or "unavailable" when
// another process holds it (capture goes on over the socket; Claude Code's
// OTLP export and the editors' event routes are off).
const TCPHeader = "X-Clued-Tcp"

// The values of TCPHeader.
const (
	TCPListening   = "listening"
	TCPUnavailable = "unavailable"
)

// OTLPHeader is the header of GET /health that says whether the daemon's
// OTLP receiver (Claude Code's export, over HTTPS on its own port) is
// served: TCPListening, TCPUnavailable when another process holds its
// port, or OTLPOff when its certificate could not be made ready (the
// daemon log says why).
const OTLPHeader = "X-Clued-Otlp"

// OTLPOff is the OTLPHeader value of a receiver that is not served.
const OTLPOff = "off"

// ErrDown means the daemon is not running: its socket file is missing (or
// nothing answers on it).
var ErrDown = errors.New("the clued daemon is not running")

// Supported reports whether this system's local clients reach the daemon
// over the Unix socket: every system but Windows.
func Supported() bool { return runtime.GOOS != "windows" }

// MaxPathBytes is the longest socket path this system takes: sun_path
// holds 108 bytes on Linux and 104 on macOS and the BSDs, the terminating
// NUL included.
func MaxPathBytes() int {
	if runtime.GOOS == "linux" {
		return 107
	}
	return 103
}

// CheckPathLength reports a path too long for a Unix socket here, naming
// the override to use instead.
func CheckPathLength(path string) error {
	if n, limit := len(path), MaxPathBytes(); n > limit {
		return fmt.Errorf("daemon socket path %s is %d bytes, longer than the %d this system allows for a Unix socket: set socketPath in config.json (or CLUED_SOCKET_PATH) to a shorter path in a folder only you can open", path, n, limit)
	}
	return nil
}

// Endpoint is where a local client finds the daemon: Socket, the socket
// path (empty on Windows), and Port, the TCP port used only where the
// socket is not (Windows).
type Endpoint struct {
	Socket string
	Port   int
}

// TCP reports whether the endpoint is reached over TCP: only on a system
// without the socket (Windows).
func (e Endpoint) TCP() bool { return !Supported() }

// Client is an HTTP client that reaches the daemon, bounded by timeout,
// and the base URL to put the route after. Where the socket is used,
// nothing ever goes to the TCP port: each request checks the socket file
// first (Transport), and an empty Socket is an error (fail closed).
func (e Endpoint) Client(timeout time.Duration) (*http.Client, string, error) {
	if e.TCP() {
		if e.Port <= 0 {
			return nil, "", errors.New("no daemon port configured")
		}
		return &http.Client{Timeout: timeout}, "http://127.0.0.1:" + strconv.Itoa(e.Port), nil
	}
	if e.Socket == "" {
		return nil, "", errors.New("no daemon socket configured")
	}
	return &http.Client{Timeout: timeout, Transport: Transport(e.Socket)}, "http://" + SocketHost, nil
}

// Dial returns a dial function that connects to the socket at path,
// whatever network and address it is asked for, after CheckSocket: a
// missing socket is ErrDown, and a symlink, a file that is not a socket or
// one that is not the user's is never dialled.
func Dial(path string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		if err := CheckSocket(path); err != nil {
			return nil, err
		}
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}
}

// Transport dials the socket at path for every request, whatever the URL's
// host (Dial). Connections are not kept: each post stands alone, and a
// daemon that restarts is reached on its new socket.
func Transport(path string) *http.Transport {
	return &http.Transport{DialContext: Dial(path), DisableKeepAlives: true}
}

// CheckSocket reports whether the file at path may be the daemon's
// socket: ErrDown when it is missing; an error when it is a symlink, not a
// socket, or not owned by this user.
func CheckSocket(path string) error {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ErrDown
	case err != nil:
		return fmt.Errorf("daemon socket: %w", err)
	case info.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("daemon socket %s is a symlink; refused", path)
	case info.Mode()&fs.ModeSocket == 0:
		return fmt.Errorf("daemon socket %s is not a socket; refused", path)
	case !OwnedByCurrentUser(info):
		return fmt.Errorf("daemon socket %s is not owned by this user; refused", path)
	}
	return nil
}

// healthTimeout bounds a health probe.
const healthTimeout = time.Second

// Healthy reports whether the daemon answers GET /health at the endpoint
// within one second, over the same transport capture data takes (the
// socket where one is used).
func (e Endpoint) Healthy(ctx context.Context) bool {
	ok, _ := e.Health(ctx)
	return ok
}

// Health is Healthy and the daemon's TCP state (TCPHeader: TCPListening,
// TCPUnavailable, or "" from a daemon that does not say).
func (e Endpoint) Health(ctx context.Context) (ok bool, tcp string) {
	s := e.Status(ctx)
	return s.OK, s.TCP
}

// Status is what the daemon's GET /health says: whether it answers, and
// the state of its TCP port (TCPHeader) and of its OTLP receiver
// (OTLPHeader); each "" from a daemon that does not say.
type Status struct {
	OK   bool
	TCP  string
	OTLP string
}

// Status asks the daemon's GET /health.
func (e Endpoint) Status(ctx context.Context) Status {
	client, base, err := e.Client(healthTimeout)
	if err != nil {
		return Status{}
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		return Status{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Status{}
	}
	_ = resp.Body.Close()
	return Status{OK: resp.StatusCode == http.StatusOK, TCP: resp.Header.Get(TCPHeader), OTLP: resp.Header.Get(OTLPHeader)}
}
