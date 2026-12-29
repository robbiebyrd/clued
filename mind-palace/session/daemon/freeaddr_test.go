package daemon

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/porttest"
)

// addrIsKept says that an address of freeAddr stays the test's own: whatever
// answers on it is the daemon under test.
const addrIsKept = porttest.Kept

// freeAddr returns a loopback address for the daemon under test to listen on.
func freeAddr(t *testing.T) string {
	t.Helper()
	return porttest.Addr(t)
}
