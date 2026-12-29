package export_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

func leavingOut(t testing.TB, inner session.Store, folders ...string) session.Store {
	t.Helper()
	st, err := redact.FromConfig(inner, session.Config{ExcludePaths: folders}, redact.OnePerson(), redact.LocalFolders())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// A zip can have a session twice, and one of the two can be from before the folder.
func TestImportLeavesOutTheSecondCopyOfAnExcludedSession(t *testing.T) {
	inner := memsession.New()
	first := oneOf("a")
	first[1] = strings.ReplaceAll(first[1], "/repo", "/secret")
	second := oneOf("a")
	second[0] = "b"
	got, err := export.Import(ctx, leavingOut(t, inner, "/secret"), account, zipOf(t, first, second))
	if err != nil || got.LeftOut != 2 || got.FirstLeftOut != "a" || len(got.Sessions) != 0 {
		t.Errorf("imported = %+v, %v", got, err)
	}
	if _, err := inner.GetSession(ctx, account, "a"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("the session is stored: %v", err)
	}
}

// A folder that is no whole path is below that of the stored record when the file
// has none.
func TestImportAsksForTheFolderOfTheStoredRecord(t *testing.T) {
	for cwd, left := range map[string]int{"": 1, "/secret": 1, "/work": 0} {
		inner := memsession.New()
		if cwd != "" {
			must(t, inner.UpsertSession(ctx, session.Session{SessionID: "a", AccountID: account, Cwd: cwd, LastSeen: time.Now()}))
		}
		text := `{"format":"clued-session/1","session":{"session_id":"a"},"transcript_lines":[{"seq":0,"line":{"type":"user","cwd":"client"}}]}`
		got, err := export.Import(ctx, leavingOut(t, inner, "/secret/client"), account, zipOf(t, [2]string{"a", text}))
		if err != nil || got.LeftOut != left || got.Lines != 1-left {
			t.Errorf("a record in %q: %+v, %v", cwd, got, err)
		}
	}
}

// late is a store that calls once at the first record.
type late struct {
	session.Store
	once func()
}

func (s *late) UpsertSession(ctx context.Context, in session.Session) error {
	if s.once != nil {
		s.once()
		s.once = nil
	}
	return s.Store.UpsertSession(ctx, in)
}

// While a pattern does not resolve, it counts by its name. When it does so in the
// middle of a session, the lines that the store then drops are not counted.
func TestImportSaysThatASessionWasExcludedHalfway(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	real, link := filepath.Join(base, "real"), filepath.Join(base, "link")
	must(t, errors.Join(os.MkdirAll(real, 0o700), os.Symlink(real, link)))
	gone := make(chan struct{})
	defer realpath.Replace(func(dir string) (string, error) {
		if strings.HasPrefix(dir, link) {
			<-gone
		}
		return filepath.EvalSymlinks(dir)
	})()
	st := leavingOut(t, &late{Store: memsession.New(), once: func() {
		close(gone)
		time.Sleep(realpath.KeptFor + 100*time.Millisecond)
	}}, link)
	cwd, err := json.Marshal(real)
	must(t, err)
	path := filepath.Join(t.TempDir(), "a.jsonl")
	must(t, os.WriteFile(path, []byte(`{"type":"user","cwd":`+string(cwd)+`}`+"\n"), 0o600))
	got, err := export.Import(ctx, st, account, path)
	if err == nil || !strings.Contains(err.Error(), "while it was stored") || strings.Contains(err.Error(), base) || got.Lines != 0 || len(got.Sessions) != 0 {
		t.Errorf("imported = %+v, %v", got, err)
	}
}
