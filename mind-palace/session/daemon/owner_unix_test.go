//go:build unix

package daemon

import (
	"os"
	"testing"
)

func TestOwnedByCurrentUser(t *testing.T) {
	own, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !ownedByCurrentUser(own) {
		t.Error("a directory just made is not owned by this user")
	}
	if os.Geteuid() == 0 {
		t.Skip("root owns the system directories")
	}
	system, err := os.Stat("/")
	if err != nil {
		t.Fatal(err)
	}
	if ownedByCurrentUser(system) {
		t.Error("/ counts as owned by this user")
	}
}
