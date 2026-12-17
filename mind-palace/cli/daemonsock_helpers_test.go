package cli

import (
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
)

// squatter listens on a loopback TCP port as another local user could
// while the daemon is down, recording every request it receives.
type squatter struct {
	mu    sync.Mutex
	paths []string
	port  int
}

func newSquatter(t *testing.T) *squatter {
	t.Helper()
	s := &squatter{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	s.port = srv.Listener.Addr().(*net.TCPAddr).Port
	return s
}

func (s *squatter) portString() string { return strconv.Itoa(s.port) }

// hits is what the squatter received.
func (s *squatter) hits() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.paths)
}

// fakeSocket serves h on a daemon socket and points CLUED_SOCKET_PATH at
// it.
func fakeSocket(t *testing.T, h http.Handler) string {
	t.Helper()
	p := socktest.Serve(t, h)
	t.Setenv("CLUED_SOCKET_PATH", p)
	return p
}
