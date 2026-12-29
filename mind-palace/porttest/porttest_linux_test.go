package porttest_test

import (
	"errors"
	"net"
	"syscall"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/porttest"
)

// The port is taken from the start, not only once somebody listens: who does
// not set SO_REUSEADDR is refused it, and the kernel offers it to nobody.
func TestAddrHoldsItsPortWhileNobodyListens(t *testing.T) {
	addr := porttest.Addr(t)
	plain := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var set error
		if err := c.Control(func(fd uintptr) {
			set = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 0)
		}); err != nil {
			return err
		}
		return set
	}}
	ln, err := plain.Listen(t.Context(), "tcp", addr)
	if err == nil {
		ln.Close()
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("a listener that does not share the port: %v, want %v", err, syscall.EADDRINUSE)
	}
}
