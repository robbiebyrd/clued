package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// The daemon's own state is asked for, and no store is opened for it.
func TestSessionStatus(t *testing.T) {
	if !daemonsock.Supported() {
		t.Skip("no daemon socket on this system")
	}
	sessionEnv(t, memsession.New())
	dir := privateDir(t)
	rollouts := filepath.Join(dir, "codex", "sessions")
	const name = "rollout-2026-12-23T10-00-00-01a2b000-0000-7000-8000-000000000001.jsonl"
	if err := os.MkdirAll(rollouts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rollouts, name), []byte(`{"type":"other"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, fmt.Appendf(nil, `{"codexCapture": true, "codexSessionsDir": %q}`, rollouts), 0o600); err != nil {
		t.Fatal(err)
	}

	got := sessionResult(t, runSessionConfig(t, cfg, "status")).(map[string]any)
	want := map[string]any{"running": false, "codex": map[string]any{"capture": true, "sessions_dir": rollouts, "hooks_missing": []any{}, "stopped": []any{}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("without a daemon: %v", got)
	}

	rc := startCommand(t, "session", "--config", cfg, "daemon", "--addr", freeAddr(t))
	defer rc.stop(t)
	ep := daemonsock.Endpoint{Socket: filepath.Join(dir, daemonsock.FileName)}
	waitFor(t, "the report of the file", func() bool {
		r, err := ep.Report(context.Background())
		return err == nil && len(r.Codex.Stopped) == 1
	})
	openSessionStore = func(context.Context, session.Config) (session.Store, error) {
		t.Error("the store was opened")
		return memsession.New(), nil
	}
	got = sessionResult(t, runSessionConfig(t, cfg, "status")).(map[string]any)
	want["running"] = true
	want["codex"].(map[string]any)["stopped"] = []any{map[string]any{"thread_id": "01a2b000-0000-7000-8000-000000000001", "file": name, "reason": "not-a-rollout"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("with the daemon: %v", got)
	}
}

func TestSessionStatusOfAnOlderDaemonFails(t *testing.T) {
	sessionEnv(t, memsession.New())
	sock := socktest.Serve(t, http.NotFoundHandler())
	t.Setenv("CLUED_SOCKET_PATH", sock)
	r := runSession(t, "status")
	if r.code == 0 || !strings.Contains(r.stderr, "restart it") {
		t.Errorf("status = %+v", r)
	}
}
