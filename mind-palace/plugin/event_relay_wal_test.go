package plugin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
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
