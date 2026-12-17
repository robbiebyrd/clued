//go:build unix

package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// A --config folder is the user's to choose: one that lets other users in
// is refused for the socket, never changed.
func TestSessionDaemonRefusesAWideCustomConfigFolder(t *testing.T) {
	sessionEnv(t, memsession.New())
	dir := socktest.Dir(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rc := startCommand(t, "session", "--config", filepath.Join(dir, "none.json"), "daemon", "--addr", freeAddr(t))
	if code := rc.wait(t); code == 0 {
		t.Error("exit code = 0, want a refusal")
	}
	if got := rc.stderr.String(); !strings.Contains(got, "lets other users in; refused") {
		t.Errorf("stderr = %q, want the refusal", got)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("folder = %v %v, want it left at 0755", info, err)
	}
}

// The default config folder is clued's own: the daemon makes it owner-only.
func TestSessionDaemonTightensTheDefaultConfigFolder(t *testing.T) {
	sessionEnv(t, memsession.New())
	t.Setenv("HOME", socktest.Dir(t))
	dir := filepath.Dir(session.DefaultConfigPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	startCommand(t, "session", "daemon", "--addr", freeAddr(t))
	ep := daemonsock.Endpoint{Socket: filepath.Join(dir, daemonsock.FileName)}
	waitFor(t, "socket health", func() bool { return ep.Healthy(context.Background()) })
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("folder = %v %v, want 0700", info, err)
	}
}
