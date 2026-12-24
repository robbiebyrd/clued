//go:build unix

package codex_test

import (
	"path/filepath"
	"syscall"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
)

// To open a pipe would wait for its writer.
func TestAPipeIsNotOpened(t *testing.T) {
	root, name := t.TempDir(), nameOf("12-00-00", thread)
	must(t, syscall.Mkfifo(filepath.Join(root, name), 0o600))
	if f, err := codex.Root(root).Open(name); err == nil {
		f.Close()
		t.Error("it was opened")
	}
	if list, err := codex.Root(root).List(); err != nil || len(list) != 0 {
		t.Errorf("List = %v, %v", list, err)
	}
}
