package backfill_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

const outside = `{"type":"user","cwd":"/elsewhere","message":{"role":"user","content":"a"}}` + "\n"

// relative names a folder that is no whole path.
const relative = `{"type":"user","cwd":"client-x"}` + "\n"

var inside = strings.ReplaceAll(outside, "/elsewhere", "/secret/client-x")

// writeSubagent writes the transcript of a subagent of the session.
func writeSubagent(t *testing.T, projects, dir, id, content string) string {
	t.Helper()
	path := filepath.Join(projects, dir, id, "subagents", "agent-a1.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// leavingOut is a store that leaves out the folders, and what it writes to.
func leavingOut(t *testing.T, folders ...string) (st, inner session.Store) {
	t.Helper()
	inner = memsession.New()
	st, err := redact.FromConfig(inner, session.Config{ExcludePaths: folders})
	if err != nil {
		t.Fatal(err)
	}
	return st, inner
}

func isStored(t *testing.T, st session.Store, id string) bool {
	t.Helper()
	_, err := st.GetSession(context.Background(), "acc", id)
	if err != nil && !errors.Is(err, session.ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

// Nothing of an excluded session is stored, its record included, and it is counted
// as left out.
func TestRunJudgesASessionBeforeItStoresIt(t *testing.T) {
	for name, c := range map[string]struct {
		write  func(dir string)
		stored bool
	}{
		// The name of its folder stands for /secret/client/x.
		"the first line names the folder": {write: func(dir string) {
			writeSession(t, dir, "-secret-client-x", "s1", inside+outside)
		}},
		"a later line names it": {write: func(dir string) { writeSession(t, dir, "-elsewhere", "s1", outside+inside+outside) }},
		"a subagent's line names it": {write: func(dir string) {
			writeSession(t, dir, "-elsewhere", "s1", outside)
			writeSubagent(t, dir, "-elsewhere", "s1", outside+inside)
		}},
		"its transcript in another folder names it": {write: func(dir string) {
			writeSession(t, dir, "-elsewhere", "s1", outside)
			writeSession(t, dir, "-other", "s1", inside)
		}},
		"no line names it": {stored: true, write: func(dir string) {
			writeSession(t, dir, "-elsewhere", "s1", outside)
			writeSubagent(t, dir, "-elsewhere", "s1", outside)
		}},
		"a folder that cannot be told": {write: func(dir string) { writeSession(t, dir, "-elsewhere", "s1", relative) }},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			c.write(dir)
			writeSession(t, dir, "-elsewhere", "s2", outside+outside)
			st, inner := leavingOut(t, "/secret/client-*")
			stats := run(t, st, dir, "acc", nil)
			if got := isStored(t, inner, "s1"); got != c.stored {
				t.Errorf("stored = %v", got)
			}
			if n := len(lines(t, inner, "acc", "s2")); n != 2 {
				t.Errorf("the other session has %d lines", n)
			}
			if n := len(lines(t, inner, "acc", "s1")); c.stored != (n == 1) {
				t.Errorf("%d lines are stored", n)
			}
			want := backfill.Stats{Sessions: 2, Lines: 3}
			if !c.stored {
				want = backfill.Stats{Sessions: 1, Lines: 2, LeftOut: 1}
			}
			if name == "its transcript in another folder names it" {
				want.LeftOut = 2 // both of its files
			}
			if stats != want {
				t.Errorf("stats = %+v, want %+v", stats, want)
			}
		})
	}
}

// A folder that is no whole path is below that of the session's record.
func TestRunAsksForTheFolderOfTheRecord(t *testing.T) {
	for cwd, want := range map[string]int{"/elsewhere": 1, "/secret": 0} {
		dir := t.TempDir()
		writeSession(t, dir, "-elsewhere", "s1", relative)
		st, inner := leavingOut(t, "/secret/client-*")
		if err := inner.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: "acc", Cwd: cwd}); err != nil {
			t.Fatal(err)
		}
		stats := run(t, st, dir, "acc", nil)
		if n := len(lines(t, inner, "acc", "s1")); n != want || stats != (backfill.Stats{Sessions: want, Lines: want, LeftOut: 1 - want}) {
			t.Errorf("%s: %d lines, %+v", cwd, n, stats)
		}
	}
}

// What was stored of a session before it was excluded stays, and is not counted.
func TestRunLeavesWhatIsStoredOfAnExcludedSession(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, "-elsewhere", "s1", outside)
	st, inner := leavingOut(t, "/secret/client-*")
	run(t, st, dir, "acc", nil)
	if err := os.WriteFile(path, []byte(outside+inside+outside), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ = redact.FromConfig(inner, session.Config{ExcludePaths: []string{"/secret/client-*"}})
	if stats := run(t, st, dir, "acc", nil); stats != (backfill.Stats{LeftOut: 1}) {
		t.Errorf("stats = %+v", stats)
	}
	if n := len(lines(t, inner, "acc", "s1")); n != 1 {
		t.Errorf("%d lines, want the one from before", n)
	}
}

func TestRunDoesNotStoreASessionThatItCannotJudge(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("every file can be read whatever its mode")
	}
	for name, what := range map[string]func(main, sub string) string{
		"the transcript":              func(main, _ string) string { return main },
		"a subagent's transcript":     func(_, sub string) string { return sub },
		"the folder of the subagents": func(_, sub string) string { return filepath.Dir(sub) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			closed := what(writeSession(t, dir, "-elsewhere", "s1", outside), writeSubagent(t, dir, "-elsewhere", "s1", outside))
			writeSession(t, dir, "-elsewhere", "s2", outside)
			if err := os.Chmod(closed, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
			st, inner := leavingOut(t, "/secret/client-*")
			var logs bytes.Buffer
			stats, err := backfill.Run(context.Background(), st, dir, "acc", nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
			if err != nil || stats != (backfill.Stats{Sessions: 1, Lines: 1, Untold: 1}) || isStored(t, inner, "s1") {
				t.Errorf("stats = %+v, %v, stored %v", stats, err, isStored(t, inner, "s1"))
			}
			if !strings.Contains(logs.String(), "it cannot be told whether the session was in an excluded folder") {
				t.Errorf("log = %q", logs.String())
			}
			_ = os.Chmod(closed, 0o700)
			if stats := run(t, st, dir, "acc", nil); stats != (backfill.Stats{Sessions: 2, Lines: 2}) {
				t.Errorf("the next run: %+v", stats)
			}
		})
	}
}

func TestRunAsksWhatIsKnown(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"left", "untold", "fine"} {
		writeSession(t, dir, "-elsewhere", id, outside)
	}
	st, inner := leavingOut(t, "/secret/client-*")
	stats, err := backfill.Run(context.Background(), st, dir, "acc", nil, quietLogger(), func(id string) error {
		return map[string]error{"left": codex.ErrExcluded, "untold": errors.New("unreadable")}[id]
	})
	if err != nil || stats != (backfill.Stats{Sessions: 1, Lines: 1, LeftOut: 1, Untold: 1}) || isStored(t, inner, "left") || isStored(t, inner, "untold") {
		t.Errorf("stats = %+v, %v", stats, err)
	}
}

// Without excludePaths no other file is read, and a session is stored whatever its
// lines name.
func TestRunJudgesNothingWithoutExcludedFolders(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "-secret-client-x", "s1", inside)
	sub := writeSubagent(t, dir, "-secret-client-x", "s1", inside)
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	st := memsession.New()
	if stats := run(t, st, dir, "acc", nil); stats != (backfill.Stats{Sessions: 1, Lines: 1}) || !isStored(t, st, "s1") {
		t.Errorf("stats = %+v", stats)
	}
}

// The same for a folder that only a symlink makes an excluded one, in either
// direction.
func TestRunLeavesOutThroughSymlinks(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(base, "real"), filepath.Join(base, "link")
	if err := errors.Join(os.MkdirAll(filepath.Join(real, "client-a"), 0o700), os.Symlink(real, link)); err != nil {
		t.Fatal(err)
	}
	for pattern, cwd := range map[string]string{link: real, real: link} {
		for _, inSubagent := range []bool{false, true} {
			dir, inner := t.TempDir(), memsession.New()
			st, err := redact.FromConfig(inner, session.Config{ExcludePaths: []string{pattern + "/client-*"}}, redact.OnePerson(), redact.LocalFolders())
			if err != nil {
				t.Fatal(err)
			}
			named := strings.ReplaceAll(outside, "/elsewhere", cwd+"/client-a")
			if inSubagent {
				writeSession(t, dir, "-elsewhere", "s1", outside)
				writeSubagent(t, dir, "-elsewhere", "s1", named)
			} else {
				writeSession(t, dir, "-elsewhere", "s1", outside+named)
			}
			if stats := run(t, st, dir, "acc", nil); stats != (backfill.Stats{LeftOut: 1}) || isStored(t, inner, "s1") {
				t.Errorf("%s excluded, the session in %s: %+v", pattern, cwd, stats)
			}
		}
	}
}
