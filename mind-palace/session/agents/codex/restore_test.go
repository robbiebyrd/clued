package codex_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/restore"
)

// A restored file has the marks of redaction, also in its first line, by whose
// hash a file is known. It keeps its place all the same, for a program that
// followed the file before and for one that starts: nothing is stored again, the
// list of files stays, and what Codex adds goes behind the rest.
func TestARestoredMaskedFileKeepsItsPlace(t *testing.T) {
	const secret = "sk-abcdefghijklmnopqrstuvwx"
	for name, c := range map[string]struct{ cwd, tag string }{
		"the first line masked": {"/w/" + secret, "plain"},
		"a later line masked":   {"/w", secret},
		"both masked":           {"/w/" + secret, secret},
	} {
		for _, restart := range []bool{false, true} {
			t.Run(name+map[bool]string{true: ", after a restart"}[restart], func(t *testing.T) {
				r, _ := redact.New(nil)
				inner := linestore.Wrap(memsession.New())
				st := redact.Wrap(inner, r, nil)
				root := t.TempDir()
				text := madeUp(thread, "2026-12-23T10:00:00Z", c.cwd, 0) + messages(c.tag, 0, 5)
				rel := write(t, root, nameOf("10-00-00", thread), text)
				f := follow(st, root)
				must(t, f.pull(rel))
				list := files(t, st, thread)

				must(t, os.Remove(filepath.Join(root, rel)))
				res, err := restore.Session(bg, st, account, restore.Args{SessionID: thread, CodexSessionsDir: root}, "")
				must(t, err)
				if res.Notice == "" || res.FilesWritten != 1 {
					t.Fatalf("result = %+v", res)
				}
				marked := readFile(t, root, rel)
				if marked != strings.ReplaceAll(text, secret, "[REDACTED:api-key]") {
					t.Fatalf("restored %q", marked)
				}
				if restart {
					f = follow(st, root)
				}
				spy := &writes{Store: st}
				f.Store = spy
				must(t, f.pull(rel))
				if spy.n != 0 {
					t.Errorf("it wrote %d times", spy.n)
				}
				for i := range 2 {
					more := messages("since", i, i+1)
					marked += more
					write(t, root, filepath.Base(rel), marked)
					must(t, f.pull(rel))
					same(t, "the thread", st, thread, "", marked)
				}
				if got := files(t, st, thread); !reflect.DeepEqual(got, list) {
					t.Errorf("files = %+v, want %+v", got, list)
				}

				// Another first line is a file written anew, also with marks in it.
				write(t, root, filepath.Base(rel), strings.Replace(marked, `"ordinal":0`, `"ordinal":0,"x":"[PRIVATE]"`, 1))
				for _, f := range []*follower{f, follow(st, root)} {
					if err := f.pull(rel); reason(err) != codex.Rewritten {
						t.Errorf("err = %v", err)
					}
				}
				same(t, "the thread", st, thread, "", marked)
			})
		}
	}
}

// The file of a thread that comes after a restored one still finds its place.
func TestAFileAfterARestoredMaskedOne(t *testing.T) {
	r, _ := redact.New([]string{"/private"})
	st := redact.Wrap(linestore.Wrap(memsession.New()), r, nil)
	root := t.TempDir()
	one, two := madeUp(thread, "2026-12-23T10:00:00Z", "/private", 3), madeUp(thread, "2026-12-23T11:00:00Z", "/w", 2)
	rel := write(t, root, nameOf("10-00-00", thread), one)
	must(t, follow(st, root).pull(rel))
	must(t, os.Remove(filepath.Join(root, rel)))
	_, err := restore.Session(bg, st, account, restore.Args{SessionID: thread, CodexSessionsDir: root}, "")
	must(t, err)
	second := write(t, root, nameOf("11-00-00", thread+"_"+child), two)
	must(t, follow(st, root).pull(second))
	same(t, "the thread", st, thread, "", strings.ReplaceAll(one, "/private", "[REDACTED:pattern-1]"), two)
	if list := files(t, st, thread); len(list) != 2 || list[1].FirstSeq != 5 {
		t.Errorf("files = %+v", list)
	}
}

// writes counts the writes of a capture.
type writes struct {
	session.Store
	n int
}

func (w *writes) UpsertSession(ctx context.Context, s session.Session) error {
	w.n++
	return w.Store.UpsertSession(ctx, s)
}

func (w *writes) TouchSession(ctx context.Context, account, id string, at time.Time) error {
	w.n++
	return w.Store.TouchSession(ctx, account, id, at)
}

func (w *writes) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	w.n++
	return w.Store.UpsertTranscriptLines(ctx, lines)
}
