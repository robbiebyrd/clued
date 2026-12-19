package ctxsource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/code/remotecode"
	"github.com/robbiebyrd/clued/mind-palace/codegraph"
	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/codeapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// fakeGraph is an ImpactSource that records the bodies it was given and
// answers each with answer.
type fakeGraph struct {
	bodies []codeapi.ImpactBody
	answer func(n int, body codeapi.ImpactBody) (remotecode.ImpactResult, error)
}

func (f *fakeGraph) Impact(_ context.Context, body codeapi.ImpactBody) (remotecode.ImpactResult, error) {
	f.bodies = append(f.bodies, body)
	if f.answer == nil {
		return remotecode.ImpactResult{Answer: codeapi.Answer{Status: codeapi.StatusReady}}, nil
	}
	return f.answer(len(f.bodies), body)
}

// impactRepo is a repository on branch feat whose main holds lib.go,
// gone.go and notes.txt; feat changes lib.go and deletes gone.go in a
// commit, then edits lib.go again without committing.
func impactRepo(t *testing.T) string {
	t.Helper()
	dir := newRepo(t)
	git(t, dir, "checkout", "-q", "main")
	writeRepoFile(t, dir, "lib.go", "package lib\n\nfunc A() {\n\treturn\n}\n\nfunc B() {}\n")
	writeRepoFile(t, dir, "gone.go", "package lib\n\nfunc Gone() {}\n")
	writeRepoFile(t, dir, "notes.txt", "one\n")
	git(t, dir, "add", "lib.go", "gone.go", "notes.txt")
	git(t, dir, "commit", "-q", "-m", "lib")
	git(t, dir, "checkout", "-q", "-B", "feat")
	writeRepoFile(t, dir, "lib.go", "package lib\n\nfunc A() {\n\tx := 1\n\treturn\n}\n\nfunc B() {}\n")
	git(t, dir, "rm", "-q", "gone.go")
	writeRepoFile(t, dir, "notes.txt", "one\ntwo\n")
	git(t, dir, "commit", "-q", "-am", "feat")
	writeRepoFile(t, dir, "lib.go", "package lib\n\nfunc A() {\n\tx := 1\n\treturn\n}\n\nfunc B() { _ = 2 }\n")
	return dir
}

func impactDeps(root string, g ImpactSource) Deps {
	return Deps{Root: root, Git: &gitprobe.Probe{Root: root}, Graph: g}
}

func collectImpactValue(t *testing.T, d Deps, o Options) *ctxdata.Impact {
	t.Helper()
	return collectOne(t, New(d, o), "impact").(*ctxdata.Impact)
}

func TestImpactSourceAsksTheGraphAboutTheChangedRanges(t *testing.T) {
	root := impactRepo(t)
	g := &fakeGraph{answer: func(_ int, body codeapi.ImpactBody) (remotecode.ImpactResult, error) {
		caller := func(rel codegraph.Relation, qual, name, at string) codeapi.NeighborItem {
			return codeapi.NeighborItem{NeighborRow: codegraph.NeighborRow{Relation: rel, From: codegraph.NodeSummary{Name: name, QualName: qual}}, Location: at}
		}
		return remotecode.ImpactResult{
			Answer: codeapi.Answer{Status: codeapi.StatusReady, View: codeapi.ViewInfo{Session: "sess-123456789", Ref: "feat", LocalEdits: true}},
			Items: []codeapi.ImpactItem{
				{Symbol: codeapi.SymbolLine{Kind: "function", Name: "A", Location: "lib.go:3-6", Exported: true},
					Callers:   []codeapi.NeighborItem{caller(codegraph.RelCallers, "main.run", "run", "cmd/main.go:12"), caller(codegraph.RelReferences, "", "init", "x.go:3")},
					InChanged: 1, More: 2},
				{Symbol: codeapi.SymbolLine{Kind: "function", Name: "B", Location: "lib.go:8", Exported: true}, Callers: []codeapi.NeighborItem{}, InChanged: 2},
			},
			Unindexed: []string{"docs/x.md"},
			Truncated: true,
		}, nil
	}}
	d := impactDeps(root, g)
	d.SessionID = func() string { return "sess-123456789" }
	imp := collectImpactValue(t, d, Options{})
	if imp.State != ctxdata.Fresh || imp.Base != "main" || imp.Files != 2 || imp.MoreFiles || imp.Status != "ready" ||
		imp.View != "session sess-123 on branch feat" || imp.Note != "" || !imp.Truncated || fmt.Sprint(imp.Unindexed) != "[docs/x.md]" {
		t.Fatalf("impact = %+v", imp)
	}
	if len(imp.Items) != 2 || imp.Contained != 1 {
		t.Fatalf("items = %+v, contained %d", imp.Items, imp.Contained)
	}
	a := imp.Items[0]
	if a.Kind != "function" || a.Name != "A" || a.Location != "lib.go:3-6" || !a.Exported || a.InChanged != 1 || a.More != 2 ||
		fmt.Sprint(a.Callers) != "[{callers main.run cmd/main.go:12} {references init x.go:3}]" {
		t.Errorf("A = %+v", a)
	}

	if len(g.bodies) != 1 {
		t.Fatalf("%d calls, want 1", len(g.bodies))
	}
	body := g.bodies[0]
	if body.View == nil || body.View.SessionID != "sess-123456789" || body.View.Ref != "feat" {
		t.Errorf("view = %+v, want the session on feat", body.View)
	}
	if body.Limit != impactCallers || body.MaxTokens != impactTokens {
		t.Errorf("limit %d, max tokens %d", body.Limit, body.MaxTokens)
	}
	// lib.go: the committed line 4 and the uncommitted line 8; gone.go
	// deleted; notes.txt is neither code nor a document.
	if got := fmt.Sprint(body.Files); got != "[{gone.go  [] true} {lib.go  [[4 4] [8 8]] false}]" {
		t.Errorf("files = %s", got)
	}
}

// The symbols the graph reports deleted are kept when the branch removed
// a line naming them in their file (by its path at the base), and dropped
// otherwise: the default branch added them after the merge base.
func TestImpactSourceKeepsTheSymbolsTheBranchDeleted(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "checkout", "-q", "main")
	old := "package lib\n\nfunc Old() {}\n"
	for i := range 12 {
		old += fmt.Sprintf("\nfunc Keep%d() {}\n", i)
	}
	writeRepoFile(t, dir, "old.go", old)
	writeRepoFile(t, dir, "gone.go", "package lib\n\nfunc Gone() {}\n")
	git(t, dir, "add", "old.go", "gone.go")
	git(t, dir, "commit", "-q", "-m", "lib")
	git(t, dir, "checkout", "-q", "-B", "feat")
	git(t, dir, "mv", "old.go", "new.go")
	writeRepoFile(t, dir, "new.go", strings.Replace(old, "func Old() {}\n", "", 1))
	git(t, dir, "rm", "-q", "gone.go")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "feat")

	deleted := func(name, at string, exported bool) codeapi.ImpactItem {
		return codeapi.ImpactItem{Symbol: codeapi.SymbolLine{Kind: "function", Name: name, Location: at, Exported: exported}, Deleted: true,
			Callers: []codeapi.NeighborItem{{NeighborRow: codegraph.NeighborRow{Relation: codegraph.RelCallers, From: codegraph.NodeSummary{Name: "run", QualName: "main.run"}}, Location: "cmd/main.go:9"}}}
	}
	g := &fakeGraph{answer: func(int, codeapi.ImpactBody) (remotecode.ImpactResult, error) {
		return remotecode.ImpactResult{Answer: codeapi.Answer{Status: codeapi.StatusReady}, Items: []codeapi.ImpactItem{
			deleted("Old", "old.go:3", true),
			deleted("Gone", "gone.go:3", true),
			// Added on main after the merge base: on no removed line.
			deleted("Late", "old.go:40-42", true),
			deleted("Gone2", "gone.go:5", true),
			// In a file the branch did not change.
			deleted("Elsewhere", "other.go:3-4", true),
			{Symbol: codeapi.SymbolLine{Kind: "function", Name: "Keep1", Location: "new.go:6"}, Callers: []codeapi.NeighborItem{}},
		}}, nil
	}}
	imp := collectImpactValue(t, impactDeps(dir, g), Options{})
	if got := fmt.Sprint(g.bodies[0].Files); got != "[{gone.go  [] true} {new.go old.go [[2 2]] false}]" {
		t.Errorf("files = %s, want the rename with its old path", got)
	}
	var got []string
	for _, it := range imp.Items {
		got = append(got, fmt.Sprintf("%s:%v@%s", it.Name, it.Deleted, it.Location))
	}
	if strings.Join(got, " ") != "Old:true@old.go:3 Gone:true@gone.go:3 Keep1:false@new.go:6" || imp.Contained != 1 {
		t.Fatalf("items %q (contained %d), want Old and Gone deleted and Keep1", got, imp.Contained)
	}
	if c := imp.Items[0].Callers; len(c) != 1 || c[0].Name != "main.run" {
		t.Errorf("Old's callers %+v", c)
	}
}

func TestLocationPath(t *testing.T) {
	for in, want := range map[string]string{
		"a.go": "a.go", "a.go:3": "a.go", "a.go:3-5": "a.go", "dir/a:b.go:7": "dir/a:b.go", "dir/a:b.go": "dir/a:b.go", "a.go:": "a.go:",
	} {
		if got := locationPath(in); got != want {
			t.Errorf("locationPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestImpactSourceTakesTheNewestSessionWithoutOne(t *testing.T) {
	root := impactRepo(t)
	g := &fakeGraph{}
	d := impactDeps(root, g)
	d.Sessions = &fakeSessions{snap: &ctxdata.SessionSnapshot{SessionID: "newest"}}
	collectImpactValue(t, d, Options{})
	if v := g.bodies[0].View; v == nil || v.SessionID != "newest" || v.Ref != "feat" {
		t.Fatalf("view = %+v, want the newest session on feat", v)
	}

	// The store skipped, or no session: the branch alone.
	for _, c := range []struct {
		name string
		s    SessionSource
		o    Options
	}{{"NoStore", d.Sessions, Options{NoStore: true}}, {"none captured", &fakeSessions{}, Options{}}, {"store down", &fakeSessions{err: errors.New("down")}, Options{}}} {
		g := &fakeGraph{}
		d := impactDeps(root, g)
		d.Sessions = c.s
		collectImpactValue(t, d, c.o)
		if v := g.bodies[0].View; v == nil || v.SessionID != "" || v.Ref != "feat" {
			t.Errorf("%s: view = %+v, want branch feat", c.name, v)
		}
	}
}

func TestImpactSourceRetriesAnUnknownSessionWithTheBranch(t *testing.T) {
	root := impactRepo(t)
	g := &fakeGraph{answer: func(n int, _ codeapi.ImpactBody) (remotecode.ImpactResult, error) {
		if n == 1 {
			return remotecode.ImpactResult{}, fmt.Errorf("%w: POST graph/impact: session not found", remotecode.ErrUnknownSession)
		}
		return remotecode.ImpactResult{Answer: codeapi.Answer{Status: codeapi.StatusReady, View: codeapi.ViewInfo{Ref: "feat"}}}, nil
	}}
	d := impactDeps(root, g)
	d.SessionID = func() string { return "sess-unknown-1" }
	imp := collectImpactValue(t, d, Options{})
	if len(g.bodies) != 2 || g.bodies[1].View == nil || g.bodies[1].View.SessionID != "" || g.bodies[1].View.Ref != "feat" {
		t.Fatalf("calls %+v, want a retry with the branch alone", g.bodies)
	}
	if imp.State != ctxdata.Fresh || imp.View != "branch feat" ||
		imp.Note != "the code graph does not know session sess-unk (code sync off for this worktree?): branch feat without its local edits" {
		t.Fatalf("impact = %+v", imp)
	}
}

func TestImpactSourceIsDisabled(t *testing.T) {
	root := impactRepo(t)
	unsupported := &fakeGraph{answer: func(int, codeapi.ImpactBody) (remotecode.ImpactResult, error) {
		return remotecode.ImpactResult{}, fmt.Errorf("%w: no route", remotecode.ErrUnsupported)
	}}
	noBase := newRepo(t)
	git(t, noBase, "branch", "-q", "-m", "main", "trunk")
	detached := impactRepo(t)
	git(t, detached, "checkout", "-q", "--detach")
	notRepo := t.TempDir()
	for _, c := range []struct {
		name     string
		d        Deps
		sentinel string
	}{
		{"local mode", Deps{Root: root, Git: &gitprobe.Probe{Root: root}}, impactNoServer},
		{"no graph on the server", impactDeps(root, unsupported), impactNoGraph},
		{"no base", impactDeps(noBase, &fakeGraph{}), impactNoBase},
		{"detached HEAD", impactDeps(detached, &fakeGraph{}), impactNoBase},
		{"not a repository", impactDeps(notRepo, &fakeGraph{}), impactNoBase},
		{"nil git", Deps{Root: root, Graph: &fakeGraph{}}, impactNoBase},
	} {
		imp := collectImpactValue(t, c.d, Options{})
		if imp.State != ctxdata.Disabled || imp.Sentinel != c.sentinel {
			t.Errorf("%s: %+v, want disabled %q", c.name, imp.Meta, c.sentinel)
		}
	}
}

func TestImpactSourceAtTheBaseIsFreshAndEmpty(t *testing.T) {
	root := impactRepo(t)
	git(t, root, "checkout", "-q", "--", "lib.go")
	git(t, root, "reset", "-q", "--hard", "main")
	g := &fakeGraph{}
	imp := collectImpactValue(t, impactDeps(root, g), Options{})
	if imp.State != ctxdata.Fresh || imp.Files != 0 || len(imp.Items) != 0 || imp.Base != "main" {
		t.Fatalf("impact = %+v", imp)
	}
	if len(g.bodies) != 0 {
		t.Errorf("the graph was asked %d times about no change", len(g.bodies))
	}
}

func TestImpactSourceGraphFailures(t *testing.T) {
	root := impactRepo(t)
	for _, c := range []struct {
		name     string
		err      error
		cause    string
		sentinel string
	}{
		{"unreachable", fmt.Errorf("remote: POST x: %w", &url.Error{Op: "Post", URL: "https://x", Err: errors.New("connection refused")}), "unreachable", "code graph unavailable (unreachable)"},
		{"graph down", fmt.Errorf("%w: 503", remotecode.ErrUnavailable), "graph down", "code graph unavailable (graph down)"},
		{"unauthorized", fmt.Errorf("%w: 401", remote.ErrUnauthorized), "unauthorized", "code graph unavailable (unauthorized)"},
		{"forbidden", fmt.Errorf("%w (%w)", remotecode.ErrForbidden, remote.ErrForbidden), "forbidden", "code graph unavailable (forbidden)"},
		{"timeout", fmt.Errorf("remote: %w", context.DeadlineExceeded), "timeout", "unavailable (timeout)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := &fakeGraph{answer: func(int, codeapi.ImpactBody) (remotecode.ImpactResult, error) {
				return remotecode.ImpactResult{}, c.err
			}}
			s, _ := New(impactDeps(root, g), Options{}).ByName("impact")
			v, err := s.Collect(context.Background())
			if err == nil {
				t.Fatalf("want an error, got %+v", v)
			}
			if !errors.Is(err, c.err) && !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err %v no longer matches %v", err, c.err)
			}
			if got := errorText(err); got != c.cause {
				t.Errorf("cause = %q, want %q", got, c.cause)
			}
			if got := s.Sentinel(err); got != c.sentinel {
				t.Errorf("sentinel = %q, want %q", got, c.sentinel)
			}
		})
	}
}

func TestImpactSourceOverRemotecode(t *testing.T) {
	root := impactRepo(t)
	store := func(t *testing.T, addr string) ImpactSource {
		t.Helper()
		c, err := remote.New(session.Config{ServerURL: addr, ServerToken: "t"})
		if err != nil {
			t.Fatal(err)
		}
		st, err := remotecode.New(c, "github.com__o__r")
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	// A server without the impact route (an older release): disabled.
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	imp := collectImpactValue(t, impactDeps(root, store(t, old.URL)), Options{})
	if imp.State != ctxdata.Disabled || imp.Sentinel != impactNoGraph {
		t.Fatalf("old server: %+v", imp.Meta)
	}
	// A server that cannot be reached: unavailable, by cause.
	down := httptest.NewServer(http.NotFoundHandler())
	addr := down.URL
	down.Close()
	s, _ := New(impactDeps(root, store(t, addr)), Options{}).ByName("impact")
	_, err := s.Collect(context.Background())
	if err == nil || errorText(err) != "unreachable" || s.Sentinel(err) != "code graph unavailable (unreachable)" {
		t.Fatalf("down server: %v (%q)", err, s.Sentinel(err))
	}
}

func TestImpactSentinelOfGitFailuresAndTheBudget(t *testing.T) {
	s, _ := New(Deps{}, Options{}).ByName("impact")
	for _, err := range []error{ErrBudget, fmt.Errorf("%w: boom", ErrPanic), errors.New("git: exit status 128")} {
		if got := s.Sentinel(err); got != collect.Fallback("IMPACT", nil) {
			t.Errorf("Sentinel(%v) = %q", err, got)
		}
	}
}

func TestImpactFingerprint(t *testing.T) {
	root := impactRepo(t)
	sum := func(d Deps) string {
		t.Helper()
		s, _ := New(d, Options{}).ByName("impact")
		v, ok := s.Rule.Fingerprint(context.Background())
		if !ok {
			t.Fatal("not ok")
		}
		return v
	}
	base := impactDeps(root, &fakeGraph{})
	base.ServerURL, base.SessionID = "https://a", func() string { return "s1" }
	ref := sum(base)
	d := base
	d.SessionID = func() string { return "s2" }
	if sum(d) == ref {
		t.Error("the fingerprint does not follow the session")
	}
	d = base
	d.ServerURL = "https://b"
	if sum(d) == ref {
		t.Error("the fingerprint does not follow the server")
	}
	git(t, root, "commit", "-q", "-am", "more")
	if sum(base) == ref {
		t.Error("the fingerprint does not follow a commit")
	}
}

func TestLazyGraphOpensOnFirstUse(t *testing.T) {
	opened := 0
	fail := true
	g := LazyGraph(func(context.Context) (ImpactSource, error) {
		opened++
		if fail {
			return nil, errors.New("no slug")
		}
		return &fakeGraph{}, nil
	})
	if opened != 0 {
		t.Fatal("opened before use")
	}
	if _, err := g.Impact(context.Background(), codeapi.ImpactBody{}); err == nil {
		t.Fatal("an open failure gave no error")
	}
	fail = false
	for range 2 {
		if _, err := g.Impact(context.Background(), codeapi.ImpactBody{}); err != nil {
			t.Fatal(err)
		}
	}
	if opened != 2 {
		t.Fatalf("opened %d times, want 2 (the failure, then once)", opened)
	}
}
