// Package socktest serves handlers on Unix sockets for tests of the
// clients that reach the daemon over its socket.
package socktest

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// Dir is a new 0700 folder with a short path (a socket path must fit in
// about 100 bytes, more than t.TempDir leaves for long test names),
// removed when the test ends; a folder that cannot be removed fails the
// test, as with t.TempDir. It skips the test where no socket is used
// (Windows).
func Dir(t testing.TB) string {
	t.Helper()
	if !daemonsock.Supported() {
		t.Skip("no daemon socket on this system")
	}
	dir, err := os.MkdirTemp("", "cs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("socktest.Dir: %v", err)
		}
	})
	return dir
}

// Serve serves h on a new socket (daemon.sock in a new Dir) until the test
// ends and returns its path.
func Serve(t testing.TB, h http.Handler) string {
	t.Helper()
	path := filepath.Join(Dir(t), daemonsock.FileName)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return path
}
