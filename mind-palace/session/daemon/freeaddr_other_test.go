//go:build !linux

package daemon

import (
	"net"
	"testing"
)

// addrIsKept says that an address of freeAddr stays the test's own. Here it
// does not: another process can get the port before the daemon under test
// listens on it, or after a refusal, so an answer on it says nothing.
const addrIsKept = false

// freeAddr returns a loopback address that was free a moment ago.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}
