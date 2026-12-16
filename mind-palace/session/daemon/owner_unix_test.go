//go:build unix

package daemon

import (
	"os"
	"path/filepath"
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

func TestTrustedLinkOwner(t *testing.T) {
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	// This user's own, and root's ("/" stands in for a system link).
	for _, path := range []string{link, "/"} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !ownedByUserOrRoot(info) {
			t.Errorf("%s is not trusted", path)
		}
	}
}

func TestLinksTrustedGivesUpOnALoop(t *testing.T) {
	loop := filepath.Join(t.TempDir(), "loop")
	if err := os.Symlink("loop", loop); err != nil {
		t.Fatal(err)
	}
	if linksTrusted(loop, ownedByUserOrRoot) {
		t.Error("a symlink loop is trusted")
	}
}
