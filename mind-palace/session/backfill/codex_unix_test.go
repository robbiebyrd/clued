//go:build unix

package backfill_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// What cannot be read is named, a whole folder too: the import would otherwise
// seem to have everything.
func TestCodexNamesTheFoldersItCannotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	const hidden, listed = "01a2b000-0000-7000-8000-000000000004", "01a2b000-0000-7000-8000-000000000005"
	write(t, root, "a/"+rolloutName("10-00-00", thread), rollout(thread, thread, "10-00-00", "/w", "m", 1))
	write(t, root, "b/"+rolloutName("10-00-01", hidden), rollout(hidden, hidden, "10-00-01", "/w", "m", 1))
	file := write(t, root, "c/"+rolloutName("10-00-02", other), rollout(other, other, "10-00-02", "/w", "m", 1))
	write(t, root, "d/"+rolloutName("10-00-03", listed), rollout(listed, listed, "10-00-03", "/w", "m", 1))
	// The names in d can be read, and nothing else of its files.
	for path, mode := range map[string]os.FileMode{filepath.Join(root, "b"): 0, file: 0, filepath.Join(root, "d"): 0o400} {
		must(t, os.Chmod(path, mode))
		t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	}

	stats, logs := runCodex(t, st, root)
	want := backfill.CodexStats{Files: 2, Sessions: 1, Lines: 3, Stopped: []daemonsock.CodexStopped{
		{File: "b", Reason: codex.Unreadable},
		{ThreadID: listed, File: "d/" + rolloutName("10-00-03", listed), Reason: codex.Unreadable},
		{ThreadID: other, File: "c/" + filepath.Base(file), Reason: codex.Unreadable},
	}}
	if !reflect.DeepEqual(stats, want) {
		t.Errorf("stats =\n%+v, want\n%+v", stats, want)
	}
	if strings.Count(logs, "\n") != 3 || !strings.Contains(logs, "file=b ") {
		t.Errorf("logs = %s", logs)
	}

	must(t, os.Chmod(filepath.Join(root, "b"), 0o700))
	must(t, os.Chmod(filepath.Join(root, "d"), 0o700))
	if stats, _ := runCodex(t, st, root); stats.Files != 4 || stats.Lines != 6 || len(stats.Stopped) != 1 {
		t.Errorf("the next run: %+v", stats)
	}
}
