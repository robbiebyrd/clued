//go:build !linux

package porttest

import (
	"net"
	"testing"
)

// Kept says that the port of an Addr stays the test's own until the test
// ends. Here it does not: another process can get the port before what the
// test starts listens on it, or after that has stopped, so an answer on it
// says nothing about the code under test.
const Kept = false

// Addr returns a loopback address that was free a moment ago.
func Addr(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}
