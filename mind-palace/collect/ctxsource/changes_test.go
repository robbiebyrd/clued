package ctxsource

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
)

// fakeLookup is a DocSource that also answers DocLookup from a fixed set
// of documents per kind.
type fakeLookup struct {
	fakeDocs
	docs  map[string][]ctxdata.DocSummary
	err   error
	asked map[string][]string
}

func (f *fakeLookup) Summaries(_ context.Context, kind string, ids []string) ([]ctxdata.DocSummary, error) {
	if f.asked == nil {
		f.asked = map[string][]string{}
	}
	f.asked[kind] = append(f.asked[kind], ids...)
	if f.err != nil {
		return nil, f.err
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	out := []ctxdata.DocSummary{}
	for _, d := range f.docs[kind] {
		if want[d.ID] {
			out = append(out, d)
		}
	}
	return out, nil
}

func writeRepoFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func collectChanges(t *testing.T, d Deps, o Options) *ctxdata.Changes {
	t.Helper()
	return collectOne(t, New(d, o), "changes").(*ctxdata.Changes)
}

func TestChangesSource(t *testing.T) {
	branchSentinel := collect.Fallback("BRANCH", nil)

	t.Run("disabled", func(t *testing.T) {
		notRepo := t.TempDir()
		detached := newRepo(t)
		git(t, detached, "checkout", "-q", "--detach")
		noBase := newRepo(t)
		git(t, noBase, "branch", "-q", "-m", "main", "trunk") // no main, master or origin
		unborn := t.TempDir()
		git(t, unborn, "init", "-q", "-b", "main")
		cases := []struct {
			name string
			deps Deps
		}{
			{"nil git", Deps{Root: notRepo}},
			{"not a repository", Deps{Root: notRepo, Git: &gitprobe.Probe{Root: notRepo}}},
			{"detached HEAD", Deps{Root: detached, Git: &gitprobe.Probe{Root: detached}}},
			{"no base", Deps{Root: noBase, Git: &gitprobe.Probe{Root: noBase}}},
			{"no commits yet", Deps{Root: unborn, Git: &gitprobe.Probe{Root: unborn}}},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				v := collectChanges(t, c.deps, Options{})
				if v.State != ctxdata.Disabled || v.Sentinel != branchSentinel {
					t.Fatalf("state %q sentinel %q, want disabled %q", v.State, v.Sentinel, branchSentinel)
				}
			})
		}
	})

	t.Run("HEAD at the base", func(t *testing.T) {
		root := newRepo(t)
		git(t, root, "checkout", "-q", "main")
		v := collectChanges(t, Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
		if v.State != ctxdata.Fresh || v.BaseRef != "main" || v.MergeBase == "" || v.MergeBaseTime.IsZero() {
			t.Fatalf("changes = %+v", v)
		}
		if len(v.Commits) != 0 || v.MoreCommits || len(v.Files) != 0 || v.Added != 0 || v.Removed != 0 {
			t.Fatalf("HEAD at the base has changes: %+v", v)
		}
	})

	t.Run("the branch against its base", func(t *testing.T) {
		root := newRepo(t) // main: a.txt, b.txt; feat: c.txt
		git(t, root, "checkout", "-q", "main")
		writeRepoFile(t, root, "docs/stories/0002-def-bug-gone-away.md", "a story that goes\n")
		git(t, root, "add", ".")
		git(t, root, "commit", "-q", "-m", "a story")
		git(t, root, "checkout", "-q", "feat")
		git(t, root, "merge", "-q", "--no-edit", "main")
		// Remote-tracking main is the base when it exists, as for Git.
		git(t, root, "update-ref", "refs/remotes/origin/main", "main")
		writeRepoFile(t, root, "docs/stories/0001-abc-feat-x.md", "a new story\n")
		writeRepoFile(t, root, "docs/plans/0003-ghi-impl-plan-y.md", "plan\n")
		writeRepoFile(t, root, "docs/plans/notes.md", "not a document\n")
		writeRepoFile(t, root, "a.txt", "a.txt\nmore\n")
		git(t, root, "rm", "-q", "docs/stories/0002-def-bug-gone-away.md")
		git(t, root, "add", ".")
		git(t, root, "commit", "-q", "-m", "docs")

		docs := &fakeLookup{docs: map[string][]ctxdata.DocSummary{
			"story": {{ID: "0001-abc", Type: "feat", Status: "in_progress", Title: "X"}},
			"plan":  {{ID: "0003-ghi", Type: "impl", Status: "ready", Title: "Plan Y"}},
		}}
		v := collectChanges(t, Deps{Root: root, Git: &gitprobe.Probe{Root: root}, Docs: docs}, Options{})
		if v.State != ctxdata.Fresh || v.BaseRef != "origin/main" || v.MergeBase == "" {
			t.Fatalf("changes = %+v", v)
		}
		var subjects []string
		for _, c := range v.Commits {
			subjects = append(subjects, c.Subject)
		}
		// The merge of main is the branch's own; main's commits are not.
		if got := strings.Join(subjects, ","); got != "docs,Merge branch 'main' into feat,add c.txt" || v.MoreCommits {
			t.Fatalf("commits = %s (more %v)", got, v.MoreCommits)
		}
		if len(v.Files) != 6 || v.Added != 5 || v.Removed != 1 {
			t.Fatalf("files = %+v, +%d -%d; want 6 files, +5 -1", v.Files, v.Added, v.Removed)
		}
		wantStories := []ctxdata.DocSummary{
			{ID: "0001-abc", Type: "feat", Status: "in_progress", Title: "X"},
			{ID: "0002-def", Type: "bug", Status: "deleted", Title: "gone away"},
		}
		if fmt.Sprint(v.Stories) != fmt.Sprint(wantStories) {
			t.Fatalf("stories = %+v, want %+v", v.Stories, wantStories)
		}
		if len(v.Plans) != 1 || v.Plans[0].ID != "0003-ghi" || v.Plans[0].Status != "ready" {
			t.Fatalf("plans = %+v", v.Plans)
		}
		if got := strings.Join(docs.asked["plan"], ","); got != "0003-ghi" {
			t.Fatalf("plan ids asked = %s; notes.md is no document", got)
		}

		// Without a lookup, or when it fails, the documents still list from
		// their file names, with no status: the store is not the branch.
		for name, d := range map[string]DocSource{
			"no lookup":     &fakeDocs{},
			"lookup fails":  &fakeLookup{err: errors.New("store down")},
			"no doc source": nil,
		} {
			v := collectChanges(t, Deps{Root: root, Git: &gitprobe.Probe{Root: root}, Docs: d}, Options{})
			want := []ctxdata.DocSummary{
				{ID: "0001-abc", Type: "feat", Title: "x"},
				{ID: "0002-def", Type: "bug", Title: "gone away"},
			}
			if v.State != ctxdata.Fresh || fmt.Sprint(v.Stories) != fmt.Sprint(want) || len(v.Plans) != 1 {
				t.Errorf("%s: stories %+v plans %+v", name, v.Stories, v.Plans)
			}
		}
		// NoDocs keeps the lookup out, as it does for Stories and Plans.
		asked := &fakeLookup{}
		collectChanges(t, Deps{Root: root, Git: &gitprobe.Probe{Root: root}, Docs: asked}, Options{NoDocs: true})
		if len(asked.asked) != 0 {
			t.Fatalf("NoDocs still looked documents up: %v", asked.asked)
		}
	})

	t.Run("caps", func(t *testing.T) {
		root := newRepo(t)
		if err := os.Remove(filepath.Join(root, "dirty.txt")); err != nil {
			t.Fatal(err)
		}
		wantAdded := 0
		for i := range 120 {
			lines := i%3 + 1
			wantAdded += lines
			writeRepoFile(t, root, fmt.Sprintf("many/f%03d.txt", i), strings.Repeat("x\n", lines))
		}
		git(t, root, "add", ".")
		git(t, root, "commit", "-q", "-m", "many files")
		for i := range 50 {
			git(t, root, "commit", "-q", "--allow-empty", "-m", fmt.Sprintf("empty %d", i))
		}
		v := collectChanges(t, Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, Options{})
		if len(v.Files) != 100 || !v.MoreFiles {
			t.Fatalf("%d files listed (more %v), want 100 and more", len(v.Files), v.MoreFiles)
		}
		// feat's c.txt plus the 120: every file counts in the totals.
		if v.Added != wantAdded+1 || v.Removed != 0 {
			t.Fatalf("totals +%d -%d, want +%d -0", v.Added, v.Removed, wantAdded+1)
		}
		if len(v.Commits) != 50 || !v.MoreCommits || v.Commits[0].Subject != "empty 49" {
			t.Fatalf("%d commits listed (more %v), want the newest 50 and more", len(v.Commits), v.MoreCommits)
		}
	})
}

func TestChangesSourceFailuresAreErrors(t *testing.T) {
	root := newRepo(t)
	boom := errors.New("git: signal: killed")
	for _, cmd := range []string{"merge-base", "log", "diff"} {
		t.Run(cmd, func(t *testing.T) {
			r := runnerFunc(func(name string, args ...string) (string, error) {
				if len(args) > 2 && args[2] == cmd {
					return "", boom
				}
				return collect.ExecRunner{}.Run(context.Background(), "", name, args...)
			})
			s, _ := New(Deps{Root: root, Git: &gitprobe.Probe{Root: root, Runner: r}}, Options{}).ByName("changes")
			if v, err := s.Collect(context.Background()); err == nil {
				t.Fatalf("a failing git %s gave %+v and no error", cmd, v)
			}
		})
	}
}

func TestBranchBase(t *testing.T) {
	root := newRepo(t)
	p := &gitprobe.Probe{Root: root}
	ref, short, mb, at, ok, err := branchBase(context.Background(), p)
	if err != nil || !ok || ref != "refs/heads/main" || short != "main" || mb == "" || at.IsZero() {
		t.Fatalf("branchBase = %q %q %q %v %v %v", ref, short, mb, at, ok, err)
	}
	main, err := p.Commits(context.Background(), "main", 1)
	if err != nil || main[0].SHA != mb {
		t.Fatalf("merge base %q, want main's tip %+v (%v)", mb, main, err)
	}

	// Histories with no common ancestor have no base.
	git(t, root, "checkout", "-q", "--orphan", "lone")
	git(t, root, "commit", "-q", "--allow-empty", "-m", "lone")
	if _, _, _, _, ok, err := branchBase(context.Background(), p); ok || err != nil {
		t.Fatalf("unrelated history: ok %v err %v, want no base", ok, err)
	}
}

func TestChangedDocs(t *testing.T) {
	files := []ctxdata.FileChange{
		{Path: "docs/stories/0001-abc-feat-new-title.md", OldPath: "docs/stories/0001-abc-feat-old-title.md"},
		{Path: "docs/stories/archive/0002-def-bug-put-away.md", OldPath: "docs/stories/0002-def-bug-put-away.md"},
		{Path: "docs/stories/0003-ghi-feat-y.md", OldPath: "elsewhere/0003-ghi-feat-y.md"},
		{Path: "docs/stories/sub/0004-jkl-feat-z.md"},
		{Path: "docs/stories/README.md"},
		{Path: "other/docs/stories/0005-mno-feat-w.md"},
	}
	lookup := &fakeLookup{docs: map[string][]ctxdata.DocSummary{
		"story": {{ID: "0002-def", Type: "bug", Status: "archived", Title: "Put away"}},
	}}
	got := changedDocs(context.Background(), lookup, "story", storyGlob, files)
	want := []ctxdata.DocSummary{
		{ID: "0001-abc", Type: "feat", Status: "deleted", Title: "new title"},
		{ID: "0002-def", Type: "bug", Status: "archived", Title: "Put away"},
		{ID: "0003-ghi", Type: "feat", Status: "deleted", Title: "y"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("docs = %+v\nwant %+v", got, want)
	}
	if got := changedDocs(context.Background(), lookup, "plan", planGlob, files); got != nil {
		t.Fatalf("plans = %+v, want none", got)
	}
}
