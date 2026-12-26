package plugin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

// walFiles is the write-ahead log at path, when there is one, and the event
// files beside it.
func walFiles(t *testing.T, path string) []string {
	t.Helper()
	files, err := filepath.Glob(path + ".*.event")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		files = append(files, path)
	}
	return files
}

// buffered is all that waits in the write-ahead log at path: the lines of the
// log and the events in files of their own.
func buffered(t *testing.T, path string) string {
	t.Helper()
	var out strings.Builder
	for _, p := range walFiles(t, path) {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(data)
	}
	return out.String()
}

func clearBuffered(t *testing.T, path string) {
	t.Helper()
	for _, p := range walFiles(t, path) {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
}

func mustNotBuffer(t *testing.T, path string) {
	t.Helper()
	if files := walFiles(t, path); len(files) != 0 {
		t.Errorf("the write-ahead log was written: %v", files)
	}
}

// Relays that run at once, with events longer than one write of the shell,
// lose none of them, also while the log is replayed.
func TestEventRelaysAtOnceLoseNoEvent(t *testing.T) {
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_RELEASE_URL=off"}
	const relays = 24
	var mu sync.Mutex
	got := map[string]int{}
	replay := func() {
		if err := wal.Flush(context.Background(), walPath, func(_ context.Context, ev session.Doc) error {
			id, _ := ev.String("session_id")
			mu.Lock()
			got[id]++
			mu.Unlock()
			return nil
		}); err != nil {
			t.Error(err)
		}
	}
	var wg sync.WaitGroup
	for i := range relays {
		wg.Go(func() {
			body, _ := json.Marshal(map[string]any{"session_id": fmt.Sprintf("s%d", i), "tool_response": strings.Repeat("some output ", 20000)})
			if r := runScript(t, hook(t, "event-relay"), string(body), env); r.code != 0 || r.stdout != "" {
				t.Errorf("got %+v", r)
			}
			replay()
		})
	}
	wg.Wait()
	replay()
	for i := range relays {
		if n := got[fmt.Sprintf("s%d", i)]; n != 1 {
			t.Errorf("event s%d is replayed %d times, want once", i, n)
		}
	}
	if left := buffered(t, walPath); left != "" {
		t.Errorf("%d bytes are left", len(left))
	}
}

// An event that the relay left while no daemon ran is found by a query for
// the account once one runs, with its session and its own time.
func TestARelayedEventIsFoundOnceTheDaemonRuns(t *testing.T) {
	requireJq(t)
	walPath := filepath.Join(t.TempDir(), "events.wal")
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_RELEASE_URL=off"}
	body := `{"session_id":"s-late","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"call-1","tool_input":{"command":"ls"},"cwd":"/work"}`
	if r := runScript(t, hook(t, "event-relay"), body, env); r.code != 0 {
		t.Fatalf("got %+v", r)
	}
	files := walFiles(t, walPath)
	if len(files) != 1 {
		t.Fatalf("the relay left %v, want one file", files)
	}
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond) // it has waited for an hour
	if err := os.Chtimes(files[0], at, at); err != nil {
		t.Fatal(err)
	}

	st := memsession.New()
	d := daemon.New(daemon.Options{
		Config:    session.Config{WalPath: walPath, ProjectsDir: t.TempDir(), FileHistoryDir: t.TempDir()},
		Store:     agentstore.Wrap(st, adapters.Default()),
		AccountID: "acc",
		Logger:    slog.New(slog.DiscardHandler),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, "127.0.0.1:"+closedPort(t)) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	var ids []string
	for deadline := time.Now().Add(10 * time.Second); len(ids) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var err error
		if ids, err = st.HookEventIDsByToolUse(ctx, "acc", "s-late", []string{"call-1"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(ids) != 1 {
		t.Fatalf("a query for the account finds %v, want the event", ids)
	}
	found, err := st.FindSessions(ctx, session.SessionQuery{AccountID: "acc"})
	if err != nil || len(found) != 1 || found[0]["session_id"] != "s-late" {
		t.Fatalf("sessions of the account: %v, %v", found, err)
	}
	if seen, _ := found[0]["last_seen"].(time.Time); !seen.Equal(at) {
		t.Errorf("last_seen = %v, want the time of the event, %v", seen, at)
	}
}

// On a full disk the event is lost, but no empty file waits for a day.
func TestEventRelayOnAFullDisk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no limit for the size of files")
	}
	dir := t.TempDir()
	walPath := filepath.Join(dir, "events.wal")
	full := filepath.Join(dir, "full")
	if err := os.WriteFile(full, []byte("#!/usr/bin/env bash\ntrap '' XFSZ\nulimit -f 0\nexec '"+hook(t, "event-relay")+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CLUED_PORT=" + closedPort(t), "CLUED_WAL_PATH=" + walPath, "CLUED_RELEASE_URL=off"}
	if r := runScript(t, full, `{"session_id":"s1"}`, env); r.code != 0 || r.stdout != "" {
		t.Errorf("got %+v", r)
	}
	mustNotBuffer(t, walPath)
}
