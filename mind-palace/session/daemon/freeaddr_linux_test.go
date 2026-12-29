package daemon

import (
	"net"
	"net/netip"
	"syscall"
	"testing"
)

// addrIsKept says that an address of freeAddr stays the test's own: whatever
// answers on it is the daemon under test.
const addrIsKept = true

// freeAddr returns a loopback address for the daemon under test to listen on.
// The port is held until the test ends by a socket that is bound to it and
// never listens. The kernel gives such a port to nobody who asks for any free
// one, and a connection to it is refused, but a listener that names it, as the
// daemon does, gets it: both sockets have SO_REUSEADDR, which net.Listen sets.
func freeAddr(t *testing.T) string {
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

// The port of freeAddr is refused while nobody listens, goes to a listener
// that names it, and is still the test's when that listener is gone.
func TestFreeAddrKeepsItsPort(t *testing.T) {
	addr := freeAddr(t)
	for range 2 {
		if conn, err := net.Dial("tcp", addr); err == nil {
			conn.Close()
			t.Fatal("something answers on a port nobody listens on")
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
		ln.Close()
	}
}
