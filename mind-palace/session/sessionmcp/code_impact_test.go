package sessionmcp_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/code/remotecode"
	"github.com/robbiebyrd/clued/mind-palace/codegraph"
	"github.com/robbiebyrd/clued/mind-palace/server/codeapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionmcp"
)

// impactGraph is a code env's client whose Impact records the bodies it
// was given and answers each with answer.
type impactGraph struct {
	sessionmcp.CodeGraph
	mu     sync.Mutex
	bodies []codeapi.ImpactBody
	answer func(body codeapi.ImpactBody) (remotecode.ImpactResult, error)
}

func (g *impactGraph) Impact(_ context.Context, body codeapi.ImpactBody) (remotecode.ImpactResult, error) {
	g.mu.Lock()
	g.bodies = append(g.bodies, body)
	g.mu.Unlock()
	if g.answer == nil {
		return remotecode.ImpactResult{Answer: codeapi.Answer{Status: codeapi.StatusReady}}, nil
	}
	return g.answer(body)
}

func (g *impactGraph) sent() []codeapi.ImpactBody {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]codeapi.ImpactBody(nil), g.bodies...)
}

// impactTools are the session tools of a seeded code env whose Impact is
// g's, as view says.
func impactTools(t *testing.T, view sessionmcp.CodeView, g *impactGraph) *sessionmcp.Tools {
	t.Helper()
	e := newCodeEnv(t, codeEnvOptions{})
	e.seed()
	g.CodeGraph = e.client()
	tools := sessionmcp.New(session.Config{}, func(context.Context) (session.Store, error) { return memsession.New(), nil }, account)
	tools.CodeGraph = func(context.Context) (sessionmcp.CodeGraph, error) { return g, nil }
	tools.CodeView = func(context.Context) sessionmcp.CodeView { return view }
	tools.CodeRecheck = -1
	return tools
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeIn(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	must(t, os.MkdirAll(filepath.Dir(p), 0o755))
	must(t, os.WriteFile(p, []byte(content), 0o644))
}

// newGitDir is an empty repository on branch, with git's configuration
// pinned.
func newGitDir(t *testing.T, branch string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "A")
	t.Setenv("GIT_AUTHOR_EMAIL", "a@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "A")
	t.Setenv("GIT_COMMITTER_EMAIL", "a@example.com")
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", branch)
	return dir
}

// impactRepo is a repository on branch feat, made the working directory:
// main holds pkg/a.go (codeBase: Alloc at 3-5, Caller at 7-9), pkg/b.go
// (B and Gone) and notes.txt; feat changes Alloc's line 4 in a commit,
// then rewrites B and deletes Gone without committing.
func impactRepo(t *testing.T) string {
	t.Helper()
	dir := newGitDir(t, "main")
	writeIn(t, dir, "pkg/a.go", codeBase)
	writeIn(t, dir, "pkg/b.go", "package pkg\n\nfunc B() {}\n\nfunc Gone() {}\n")
	writeIn(t, dir, "notes.txt", "one\n")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "base")
	gitIn(t, dir, "checkout", "-q", "-b", "feat")
	writeIn(t, dir, "pkg/a.go", strings.Replace(codeBase, "return 1", "return 2", 1))
	writeIn(t, dir, "notes.txt", "one\ntwo\n")
	gitIn(t, dir, "commit", "-q", "-am", "feat")
	writeIn(t, dir, "pkg/b.go", "package pkg\n\nfunc B() { _ = 1 }\n")
	t.Chdir(dir)
	return dir
}

func filesOf(b codeapi.ImpactBody) string { return fmt.Sprint(b.Files) }

func TestCodeImpactSendsTheWorkingDirectoryChange(t *testing.T) {
	impactRepo(t)
	g := &impactGraph{answer: func(codeapi.ImpactBody) (remotecode.ImpactResult, error) {
		return remotecode.ImpactResult{
			Answer: codeapi.Answer{Status: codeapi.StatusReady, View: codeapi.ViewInfo{Session: codeSession, Ref: "feat", LocalEdits: true}},
			Items: []codeapi.ImpactItem{
				{Symbol: codeapi.SymbolLine{ID: "pkg/a.go#pkg.Alloc", Kind: "function", Name: "Alloc", Signature: "func Alloc() int", Location: "pkg/a.go:3-5", Exported: true},
					Callers: []codeapi.NeighborItem{{NeighborRow: codegraph.NeighborRow{Relation: codegraph.RelCallers,
						From:       codegraph.NodeSummary{ID: "cmd/main.go#main.run", Name: "run", QualName: "main.run", Path: "cmd/main.go", Start: 10},
						To:         codegraph.NodeSummary{ID: "pkg/a.go#pkg.Alloc", Name: "Alloc", QualName: "pkg.Alloc", Path: "pkg/a.go", Start: 3},
						Confidence: codegraph.ConfidenceExact}, Location: "cmd/main.go:12"}},
					InChanged: 1, More: 2},
				// Deleted by the change: its name is on a removed line of pkg/b.go.
				{Symbol: codeapi.SymbolLine{ID: "pkg/b.go#pkg.Gone", Kind: "function", Name: "Gone", Location: "pkg/b.go:5", Exported: true},
					Callers: []codeapi.NeighborItem{}, Deleted: true},
				// Missing from the view without the change removing it (the
				// default branch added it): dropped.
				{Symbol: codeapi.SymbolLine{ID: "pkg/gen.go#pkg.Gen00", Kind: "function", Name: "Gen00", Location: "pkg/gen.go:2"},
					Callers: []codeapi.NeighborItem{}, Deleted: true},
			},
			Unindexed: []string{"docs/x.md"},
		}, nil
	}}
	cs := connectClient(t, impactTools(t, sessionmcp.CodeView{SessionID: codeSession, Ref: "feat"}, g).Server(), nil)

	res := decodeCode(t, call(t, cs, "code_impact", obj{"relations": []string{"callers"}}))
	bodies := g.sent()
	if len(bodies) != 1 {
		t.Fatalf("%d impact calls, want 1", len(bodies))
	}
	b := bodies[0]
	if b.View == nil || b.View.SessionID != codeSession || b.View.Ref != "" {
		t.Errorf("view %+v, want the session", b.View)
	}
	// pkg/a.go: the committed line 4; pkg/b.go: the uncommitted line 3;
	// notes.txt is neither code nor a document.
	if got := filesOf(b); got != "[{pkg/a.go  [[4 4]] false} {pkg/b.go  [[3 3]] false}]" {
		t.Errorf("files %s", got)
	}
	if b.Limit != sessionmcp.CodeImpactCallers || b.MaxTokens != sessionmcp.CodeImpactTokens || fmt.Sprint(b.Relations) != "[callers]" || b.Cursor != "" {
		t.Errorf("limit %d, max tokens %d, relations %v, cursor %q", b.Limit, b.MaxTokens, b.Relations, b.Cursor)
	}

	if res["status"] != codeapi.StatusReady || res["base"] != "main" || res["files"] != float64(2) || res["moreFiles"] != nil ||
		fmt.Sprint(res["unindexed"]) != "[docs/x.md]" || res["truncated"] != nil {
		t.Fatalf("result %v", res)
	}
	syms := list(res, "symbols")
	if len(syms) != 2 {
		t.Fatalf("symbols %v, want Alloc and Gone", syms)
	}
	alloc := syms[0]
	if alloc["at"] != "pkg/a.go:3-5" || alloc["name"] != "Alloc" || alloc["kind"] != "function" || alloc["signature"] != "func Alloc() int" ||
		alloc["id"] != "pkg/a.go#pkg.Alloc" || alloc["exported"] != true || alloc["inChanged"] != float64(1) || alloc["more"] != float64(2) || alloc["deleted"] != nil {
		t.Errorf("Alloc %v", alloc)
	}
	callers := list(alloc, "callers")
	if len(callers) != 1 || callers[0]["at"] != "cmd/main.go:12" || callers[0]["from"] != "main.run" || callers[0]["fromAt"] != "cmd/main.go:10" ||
		callers[0]["to"] != "pkg.Alloc" || callers[0]["relation"] != "callers" || callers[0]["confidence"] != codegraph.ConfidenceExact {
		t.Errorf("callers %v", callers)
	}
	if gone := syms[1]; gone["name"] != "Gone" || gone["at"] != "pkg/b.go:5" || gone["deleted"] != true {
		t.Errorf("Gone %v", gone)
	}
}

func TestCodeImpactPathsLimitTheFiles(t *testing.T) {
	impactRepo(t)
	g := &impactGraph{}
	cs := connectClient(t, impactTools(t, sessionmcp.CodeView{SessionID: codeSession}, g).Server(), nil)

	res := decodeCode(t, call(t, cs, "code_impact", obj{"paths": []string{"pkg/b.go"}}))
	if bodies := g.sent(); len(bodies) != 1 || filesOf(bodies[0]) != "[{pkg/b.go  [[3 3]] false}]" || res["files"] != float64(1) {
		t.Fatalf("bodies %+v, result %v", bodies, res)
	}
	// A directory holds its files.
	decodeCode(t, call(t, cs, "code_impact", obj{"paths": []string{"pkg/"}}))
	if bodies := g.sent(); len(bodies) != 2 || len(bodies[1].Files) != 2 {
		t.Fatalf("directory: %+v", bodies)
	}
	// Paths with no change: nothing to ask.
	res = decodeCode(t, call(t, cs, "code_impact", obj{"paths": []string{"cmd"}}))
	if note, _ := res["note"].(string); len(g.sent()) != 2 || !strings.Contains(note, "no code or document changed against main under the paths given") {
		t.Fatalf("no change under paths: %v", res)
	}
	// A path that is not relative to the repository is refused.
	for _, p := range []string{"../x", "/etc", ""} {
		if r := call(t, cs, "code_impact", obj{"paths": []string{p}}); !r.IsError || !strings.Contains(text(t, r), "relative to the repository root") {
			t.Errorf("path %q: %s", p, text(t, r))
		}
	}
}

func TestCodeImpactFallsBackToTheBranchForAnUnknownSession(t *testing.T) {
	impactRepo(t)
	g := &impactGraph{answer: func(b codeapi.ImpactBody) (remotecode.ImpactResult, error) {
		if b.View != nil && b.View.SessionID != "" {
			return remotecode.ImpactResult{}, remotecode.ErrUnknownSession
		}
		return remotecode.ImpactResult{Answer: codeapi.Answer{Status: codeapi.StatusReady, View: codeapi.ViewInfo{Ref: "feat"}},
			Items: []codeapi.ImpactItem{{Symbol: codeapi.SymbolLine{Kind: "function", Name: "Alloc", Location: "pkg/a.go:3-5"}, Callers: []codeapi.NeighborItem{}}}}, nil
	}}
	cs := connectClient(t, impactTools(t, sessionmcp.CodeView{SessionID: "sess-elsewhere", Ref: "feat"}, g).Server(), nil)
	res := decodeCode(t, call(t, cs, "code_impact", nil))
	bodies := g.sent()
	if len(bodies) != 2 || bodies[0].View.SessionID != "sess-elsewhere" || bodies[1].View == nil || bodies[1].View.Ref != "feat" ||
		bodies[1].View.SessionID != "" || filesOf(bodies[0]) != filesOf(bodies[1]) {
		t.Fatalf("bodies %+v", bodies)
	}
	note, _ := res["note"].(string)
	if syms := list(res, "symbols"); len(syms) != 1 || !strings.Contains(note, "does not know session sess-elsewhere") || !strings.Contains(note, "branch feat") {
		t.Fatalf("fallback %v", res)
	}
}

func TestCodeImpactCutsToTheBudgetAndContinues(t *testing.T) {
	impactRepo(t)
	g := &impactGraph{answer: func(b codeapi.ImpactBody) (remotecode.ImpactResult, error) {
		res := remotecode.ImpactResult{Answer: codeapi.Answer{Status: codeapi.StatusReady}}
		if b.Cursor == "" {
			res.Truncated, res.Next = true, "page-2"
		}
		return res, nil
	}}
	cs := connectClient(t, impactTools(t, sessionmcp.CodeView{SessionID: codeSession}, g).Server(), nil)

	tools, err := cs.ListTools(t.Context(), nil)
	must(t, err)
	found := false
	for _, tool := range tools.Tools {
		if tool.Name != "code_impact" {
			continue
		}
		found = true
		raw := fmt.Sprint(tool.InputSchema)
		for _, arg := range []string{"base", "paths", "relations", "max_tokens", "cursor"} {
			if !strings.Contains(raw, arg) {
				t.Errorf("code_impact schema has no %s: %s", arg, raw)
			}
		}
		if !strings.Contains(tool.Description, fmt.Sprintf("%d tokens", sessionmcp.CodeImpactTokens)) {
			t.Errorf("description %q names no budget", tool.Description)
		}
	}
	if !found {
		t.Fatal("code_impact is not listed")
	}

	first := decodeCode(t, call(t, cs, "code_impact", obj{"max_tokens": 300}))
	if first["truncated"] != true || first["next"] != "page-2" {
		t.Fatalf("first page %v", first)
	}
	second := decodeCode(t, call(t, cs, "code_impact", obj{"max_tokens": 300, "cursor": "page-2"}))
	bodies := g.sent()
	if len(bodies) != 2 || bodies[0].MaxTokens != 300 || bodies[1].MaxTokens != 300 || bodies[1].Cursor != "page-2" || second["truncated"] != nil {
		t.Fatalf("bodies %+v, second %v", bodies, second)
	}
}

// No base, no change and no repository are answers that say so, without
// a graph call; a base that names nothing is an error.
func TestCodeImpactSaysWhenThereIsNothingToCheck(t *testing.T) {
	dir := impactRepo(t)
	g := &impactGraph{}
	cs := connectClient(t, impactTools(t, sessionmcp.CodeView{SessionID: codeSession}, g).Server(), nil)
	empty := func(args obj, want string) obj {
		t.Helper()
		res := decodeCode(t, call(t, cs, "code_impact", args))
		if note, _ := res["note"].(string); !strings.Contains(note, want) || res["status"] != nil || len(list(res, "symbols")) != 0 || res["files"] != float64(0) {
			t.Errorf("%v: %v, want the note %q", args, res, want)
		}
		return res
	}

	// An explicit base: HEAD leaves only the uncommitted edit.
	decodeCode(t, call(t, cs, "code_impact", obj{"base": "HEAD"}))
	if bodies := g.sent(); len(bodies) != 1 || filesOf(bodies[0]) != "[{pkg/b.go  [[3 3]] false}]" {
		t.Fatalf("base HEAD: %+v", bodies)
	}
	if r := call(t, cs, "code_impact", obj{"base": "no-such-branch"}); !r.IsError || !strings.Contains(text(t, r), `base "no-such-branch" names no commit`) {
		t.Errorf("unknown base: %s", text(t, r))
	}

	// Nothing changed: main, clean.
	gitIn(t, dir, "checkout", "-q", "--", ".")
	gitIn(t, dir, "checkout", "-q", "main")
	if res := empty(nil, "no code or document changed against main"); res["base"] != "main" {
		t.Errorf("base %v", res["base"])
	}

	// No base: no default branch to compare with.
	solo := newGitDir(t, "solo")
	writeIn(t, solo, "a.go", "package a\n")
	gitIn(t, solo, "add", "-A")
	gitIn(t, solo, "commit", "-q", "-m", "a")
	t.Chdir(solo)
	empty(nil, "no base branch to compare with")

	// Not a repository.
	t.Chdir(t.TempDir())
	empty(nil, "not in a git repository")
	empty(obj{"base": "main"}, "not in a git repository")

	if n := len(g.sent()); n != 1 {
		t.Errorf("%d impact calls, want only base HEAD's", n)
	}
}

// Over the real route and client: the changed line 4 falls in Alloc, whose
// caller is in the changed file; pkg/b.go is not indexed.
func TestCodeImpactOverTheGraphRoute(t *testing.T) {
	impactRepo(t)
	e := newCodeEnv(t, codeEnvOptions{})
	e.seed()
	cs := connectClient(t, e.tools(sessionmcp.CodeView{SessionID: codeSession, Ref: "main"}).Server(), nil)
	res := decodeCode(t, call(t, cs, "code_impact", nil))
	syms := list(res, "symbols")
	if res["status"] != codeapi.StatusReady || len(syms) != 1 || syms[0]["at"] != "pkg/a.go:3-5" || syms[0]["name"] != "Alloc" ||
		syms[0]["inChanged"] != float64(1) || len(list(syms[0], "callers")) != 0 || fmt.Sprint(res["unindexed"]) != "[pkg/b.go]" {
		t.Fatalf("impact %v", res)
	}
}
