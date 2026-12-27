package prime

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

var update = flag.Bool("update", false, "rewrite testdata/full.golden")

// ghRunner answers gh with a fixed `gh pr list` output (or error) and fails
// every other command.
type ghRunner struct {
	out   string
	err   error
	block bool // wait for the context to end, then fail with its error
}

func (g ghRunner) Run(ctx context.Context, _ string, name string, args ...string) (string, error) {
	if name != "gh" || len(args) < 2 || args[0] != "pr" || args[1] != "list" {
		return "", os.ErrInvalid
	}
	if g.block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return g.out, g.err
}

// fixedGitDates makes the commits of a test repository, and so their
// abbreviated hashes, the same on every run.
func fixedGitDates(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-04T05:06:07Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-04T05:06:07Z")
}

// fullCollector is the collector of TestCollectSectionsInOrder with every
// section filled: a feature branch ahead of main with a dirty file, an open
// pull request, memory notes and a captured session.
func fullCollector(t *testing.T) (*Collector, string) {
	t.Helper()
	requireGit(t)
	fixedGitDates(t)
	root := repo(t)
	runGit(t, root, "remote", "add", "origin", "https://example.com/x.git")
	runGit(t, root, "checkout", "-q", "-b", "feature")
	writeFile(t, root, "new.txt", "hello\n")
	runGit(t, root, "add", "new.txt")
	runGit(t, root, "commit", "-q", "-m", "add new")
	writeFile(t, root, "dirty.txt", "x\n")
	c := collector(t, root)
	c.GH = &ghprobe.Probe{Root: root, Runner: ghRunner{out: `[{"number":12,"title":"Add new","url":"https://example.com/pr/12","state":"OPEN","isDraft":false}]`}}
	c.Memory = &fakeMemory{notes: []MemoryNote{
		{Kind: "memory-pinned", Text: "Always run make check.\n"},
		{Kind: "memory-handoff", Text: "Next: wire the listener\n", CreatedAt: t0},
	}}
	c.Sessions = &fakeSessions{snap: &SessionSnapshot{
		SessionID: "sess-9", Model: "claude-x", LiveState: "waiting", Hotness: "warm",
		StartedAt: t0, LastSeen: t0.Add(time.Hour), TopCommands: []string{"go test ./...", "ls"},
	}}
	c.Links = fakeLinks{
		{Kind: "ticket", ID: "ACME-7", Title: "Add new", URL: "https://acme.atlassian.net/browse/ACME-7", Source: "user"},
		{Kind: "pull_request", ID: "o/r#12", URL: "https://github.com/o/r/pull/12", Source: "session"},
	}
	return c, root
}

type fakeLinks []ctxdata.Link

func (f fakeLinks) Links(context.Context, string, string, string) ([]ctxdata.Link, error) {
	return f, nil
}

// normalize replaces the machine-specific temporary root in a report.
func normalize(report, root string) string {
	report = strings.ReplaceAll(report, session.EncodeProjectPath(filepath.ToSlash(root)), "<project_path>")
	return strings.ReplaceAll(report, collect.DisplayPath(root), "<root>")
}

func TestFullReportGolden(t *testing.T) {
	c, root := fullCollector(t)
	got := normalize(c.Collect(context.Background(), Options{}).String(), root) + "\n"
	path := filepath.Join("testdata", "full.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("report differs from %s:\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}
