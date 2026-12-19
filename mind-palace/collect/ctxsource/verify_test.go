package ctxsource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
)

// fakeChecks is a CheckSource that records what it was asked.
type fakeChecks struct {
	runs  []ctxdata.CheckRun
	edits []ctxdata.Edit
	err   error
	dirs  []string
	since time.Duration
}

func (f *fakeChecks) Checks(_ context.Context, dirs []string, since time.Duration) ([]ctxdata.CheckRun, []ctxdata.Edit, error) {
	f.dirs, f.since = dirs, since
	return f.runs, f.edits, f.err
}

var verifyNow = time.Date(2026, 12, 18, 14, 0, 0, 0, time.UTC)

func at(minutes int) time.Time { return verifyNow.Add(time.Duration(minutes) * time.Minute) }

func TestMarkStale(t *testing.T) {
	run := func(status string, minute int) ctxdata.CheckRun {
		return ctxdata.CheckRun{Command: "go test ./...", Status: status, At: at(minute)}
	}
	edit := func(file string, minute int) ctxdata.Edit { return ctxdata.Edit{File: file, At: at(minute)} }
	cases := []struct {
		name    string
		run     ctxdata.CheckRun
		edits   []ctxdata.Edit
		mtimes  map[string]time.Time
		moves   []gitprobe.HeadMove
		stale   bool
		reason  string
		count   int
		names   []string
		wantSts string
	}{
		{name: "edit after", run: run("passed", 0), edits: []ctxdata.Edit{edit("a.go", 5)},
			stale: true, reason: "1 file edited since", count: 1, names: []string{"a.go"}},
		{name: "edit before", run: run("passed", 0), edits: []ctxdata.Edit{edit("a.go", -5)}},
		{name: "newer mtime of a changed file", run: run("passed", 0), mtimes: map[string]time.Time{"dir/b.go": at(3)},
			stale: true, reason: "1 file edited since", count: 1, names: []string{"b.go"}},
		{name: "older mtime", run: run("passed", 0), mtimes: map[string]time.Time{"b.go": at(-3)}},
		{name: "checkout after", run: run("passed", 0), moves: []gitprobe.HeadMove{{At: at(2), Action: "checkout"}},
			stale: true, reason: "HEAD moved (checkout)"},
		{name: "commit after", run: run("passed", 0), moves: []gitprobe.HeadMove{
			{At: at(4), Action: "commit (amend)"}, {At: at(3), Action: "commit"}, {At: at(2), Action: "commit (initial)"}}},
		{name: "a changed plan or story document", run: run("passed", 0), mtimes: map[string]time.Time{
			"docs/stories/0001-abc-feat-x.md": at(3), "docs/plans/archive/0002-def-impl-y.md": at(4)}},
		{name: "a changed Markdown file that is no document", run: run("passed", 0), mtimes: map[string]time.Time{"docs/notes.md": at(3)},
			stale: true, reason: "1 file edited since", count: 1, names: []string{"notes.md"}},
		{name: "merge commit after", run: run("passed", 0), moves: []gitprobe.HeadMove{{At: at(2), Action: "commit (merge)"}},
			stale: true, reason: "HEAD moved (merge)"},
		{name: "checkout before", run: run("passed", 0), moves: []gitprobe.HeadMove{{At: at(-2), Action: "reset"}}},
		{name: "newest non-commit move names the reason", run: run("passed", 0), moves: []gitprobe.HeadMove{
			{At: at(6), Action: "commit"}, {At: at(5), Action: "pull"}, {At: at(2), Action: "checkout"}},
			stale: true, reason: "HEAD moved (pull)"},
		{name: "edits and a move", run: run("passed", 0), edits: []ctxdata.Edit{edit("a.go", 5), edit("b.go", 6)},
			moves: []gitprobe.HeadMove{{At: at(2), Action: "merge origin/main"}},
			stale: true, reason: "HEAD moved (merge origin/main); 2 files edited since", count: 2, names: []string{"b.go", "a.go"}},
		{name: "deduplicated, newest first, capped at five", run: run("passed", 0),
			edits:  []ctxdata.Edit{edit("a.go", 1), edit("b.go", 2), edit("a.go", 9), edit("c.go", 3), edit("d.go", 4), edit("e.go", 5), edit("f.go", 6)},
			mtimes: map[string]time.Time{"x/a.go": at(8), "g.go": at(7)},
			stale:  true, reason: "7 files edited since", count: 7, names: []string{"a.go", "g.go", "f.go", "e.go", "d.go"}},
		{name: "a failed run stays failed", run: run("failed", 0), edits: []ctxdata.Edit{edit("a.go", 5)},
			stale: true, reason: "1 file edited since", count: 1, names: []string{"a.go"}, wantSts: "failed"},
		{name: "a masked run can be stale", run: run("masked", 0), edits: []ctxdata.Edit{edit("a.go", 5)},
			stale: true, reason: "1 file edited since", count: 1, names: []string{"a.go"}, wantSts: "masked"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := markStale([]ctxdata.CheckRun{c.run}, c.edits, c.mtimes, c.moves)
			if len(got) != 1 {
				t.Fatalf("runs = %+v", got)
			}
			r := got[0]
			if r.Stale != c.stale || r.StaleReason != c.reason || r.EditsSince != c.count || strings.Join(r.EditedSince, ",") != strings.Join(c.names, ",") {
				t.Errorf("run = stale %v %q, %d %q; want stale %v %q, %d %q", r.Stale, r.StaleReason, r.EditsSince, r.EditedSince, c.stale, c.reason, c.count, c.names)
			}
			want := c.wantSts
			if want == "" {
				want = c.run.Status
			}
			if r.Status != want {
				t.Errorf("status = %q, want %q", r.Status, want)
			}
		})
	}

	// Each run is judged against its own time.
	runs := markStale([]ctxdata.CheckRun{run("passed", 10), run("passed", 0)}, []ctxdata.Edit{edit("a.go", 5)}, nil, nil)
	if runs[0].Stale || !runs[1].Stale {
		t.Errorf("runs = %+v, want only the older one stale", runs)
	}
}

func TestVerifySourceDisabledWithoutChecks(t *testing.T) {
	v := collectOne(t, New(Deps{Root: t.TempDir()}, Options{}), "verify")
	if m := v.Info(); m.State != ctxdata.Disabled || m.Sentinel != collect.StoreDisabled {
		t.Fatalf("verify without checks = %+v", m)
	}
}

func TestVerifySourceNoStore(t *testing.T) {
	checks := &fakeChecks{}
	v := collectOne(t, New(Deps{Root: t.TempDir(), Checks: checks}, Options{NoStore: true}), "verify")
	if m := v.Info(); m.State != ctxdata.Disabled || m.Sentinel != collect.StoreDisabled {
		t.Fatalf("verify with NoStore = %+v", m)
	}
	if checks.dirs != nil {
		t.Fatalf("NoStore still asked the store for %q", checks.dirs)
	}
}

func TestVerifySourceUnavailableOnStoreError(t *testing.T) {
	boom := errors.New("store down")
	s, _ := New(Deps{Root: t.TempDir(), Checks: &fakeChecks{err: boom}}, Options{}).ByName("verify")
	if v, err := s.Collect(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("collect = %+v, %v; want the store's error", v, err)
	}
	if got := s.Sentinel(context.DeadlineExceeded); got != "store unavailable (timeout)" {
		t.Errorf("sentinel = %q", got)
	}
	if got := s.Sentinel(ErrBudget); got != "[FALLBACK: VERIFY]" {
		t.Errorf("budget sentinel = %q", got)
	}
}

func TestVerifySourceDirs(t *testing.T) {
	repo := newRepo(t)
	top, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(top, "mind-palace")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	checks := &fakeChecks{}
	v := collectOne(t, New(Deps{Root: sub, Git: &gitprobe.Probe{Root: sub}, Checks: checks}, Options{}), "verify").(*ctxdata.Verify)
	if strings.Join(checks.dirs, "|") != top+"|"+sub || checks.since != 7*24*time.Hour {
		t.Fatalf("dirs %q since %v; want %q then %q, 7 days", checks.dirs, checks.since, top, sub)
	}
	if v.State != ctxdata.Fresh || v.Days != 7 || len(v.Runs) != 0 {
		t.Fatalf("verify = %+v", v)
	}

	// At the top level the directory is named once.
	checks = &fakeChecks{}
	collectOne(t, New(Deps{Root: top, Git: &gitprobe.Probe{Root: top}, Checks: checks}, Options{}), "verify")
	if strings.Join(checks.dirs, "|") != top {
		t.Fatalf("dirs at the top level = %q", checks.dirs)
	}

	// Outside a repository it is the directory alone.
	plain := t.TempDir()
	checks = &fakeChecks{}
	collectOne(t, New(Deps{Root: plain, Git: &gitprobe.Probe{Root: plain}, Checks: checks}, Options{}), "verify")
	if strings.Join(checks.dirs, "|") != plain {
		t.Fatalf("dirs outside a repository = %q", checks.dirs)
	}
}

// The source marks a run stale from the changed files' mtimes and HEAD's
// reflog of the real repository, and from the edits the store returned.
func TestVerifySourceMarksStale(t *testing.T) {
	repo := newRepo(t) // dirty.txt is untracked, written just now
	past := time.Now().Add(-time.Hour)
	checks := &fakeChecks{runs: []ctxdata.CheckRun{
		{Command: "go vet ./...", Status: "passed", At: time.Now().Add(time.Hour)},
		{Command: "go test ./...", Status: "passed", At: past},
	}}
	v := collectOne(t, New(Deps{Root: repo, Git: &gitprobe.Probe{Root: repo}, Checks: checks}, Options{}), "verify").(*ctxdata.Verify)
	if len(v.Runs) != 2 || v.Runs[0].Stale {
		t.Fatalf("a run after every change is current: %+v", v.Runs)
	}
	// The repository's checkout of feat and its commits are after past,
	// and dirty.txt was written after it.
	r := v.Runs[1]
	if !r.Stale || r.StaleReason != "HEAD moved (checkout); 1 file edited since" || strings.Join(r.EditedSince, ",") != "dirty.txt" {
		t.Fatalf("older run = %+v", r)
	}

	// A changed file that is gone was deleted: that is a change, now.
	if err := os.Remove(filepath.Join(repo, "a.txt")); err != nil {
		t.Fatal(err)
	}
	checks.runs = []ctxdata.CheckRun{{Command: "go vet ./...", Status: "passed", At: time.Now().Add(-time.Second)}}
	v = collectOne(t, New(Deps{Root: repo, Git: &gitprobe.Probe{Root: repo}, Checks: checks}, Options{}), "verify").(*ctxdata.Verify)
	if r := v.Runs[0]; !r.Stale || !strings.Contains(strings.Join(r.EditedSince, ","), "a.txt") {
		t.Fatalf("after a deletion = %+v", r)
	}
}

// A failure to read the reflog or the changed files fails the source: a run
// must never be reported current because staleness could not be checked.
func TestVerifySourceGitFailureIsAnError(t *testing.T) {
	repo := newRepo(t)
	boom := errors.New("git broke")
	for _, failing := range []string{"status", "reflog"} {
		t.Run(failing, func(t *testing.T) {
			runner := runnerFunc(func(name string, args ...string) (string, error) {
				for _, a := range args {
					if a == failing {
						return "", boom
					}
				}
				return collect.ExecRunner{Timeout: gitprobe.DefaultTimeout}.Run(context.Background(), "", name, args...)
			})
			checks := &fakeChecks{runs: []ctxdata.CheckRun{{Command: "go test ./...", Status: "passed", At: time.Now()}}}
			s, _ := New(Deps{Root: repo, Git: &gitprobe.Probe{Root: repo, Runner: runner}, Checks: checks}, Options{}).ByName("verify")
			if v, err := s.Collect(context.Background()); err == nil {
				t.Fatalf("collect = %+v, want an error", v)
			}
		})
	}
}
