package porttest

import (
	"net/netip"
	"syscall"
	"testing"
)

// Kept says that the port of an Addr stays the test's own until the test
// ends: whatever answers on it is what the test started. Only then does a
// check that nothing answers there say something about the code under test.
const Kept = true

// Addr returns a loopback address to listen on, or to be refused on. The port
// is held until the test ends by a socket that is bound to it and never
// listens. The kernel gives such a port to nobody who asks for any free one,
// and a connection to it is refused, but a listener that names it gets it,
// also one in a process that the test starts: both sockets have SO_REUSEADDR,
// which net.Listen sets. A program that does not set it is told that the
// address is in use.
func Addr(t testing.TB) string {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	bound, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	in4 := bound.(*syscall.SockaddrInet4)
	return netip.AddrPortFrom(netip.AddrFrom4(in4.Addr), uint16(in4.Port)).String()
}
