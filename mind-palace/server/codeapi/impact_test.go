package codeapi_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/codegraph"
	"github.com/robbiebyrd/clued/mind-palace/codegraph/memgraph"
	"github.com/robbiebyrd/clued/mind-palace/server/codeapi"
)

// impactResult is the answer of graph/impact as a client reads it.
type impactResult struct {
	Status string `json:"status"`
	View   struct {
		Layers     []string `json:"layers"`
		LocalEdits bool     `json:"localEdits"`
	} `json:"view"`
	Items     []impactItem `json:"items"`
	Unindexed []string     `json:"unindexed"`
	Truncated bool         `json:"truncated"`
	Next      string       `json:"next"`
}

type impactItem struct {
	Symbol struct {
		ID       string `json:"id"`
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		Location string `json:"location"`
		Exported bool   `json:"exported"`
	} `json:"symbol"`
	Callers   []neighborItem `json:"callers"`
	InChanged int            `json:"inChanged"`
	More      int            `json:"more"`
}

// summary is "Name[callers...]+more/inChanged" per item, in order.
func (r impactResult) summary() string {
	var parts []string
	for _, it := range r.Items {
		var callers []string
		for _, c := range it.Callers {
			callers = append(callers, c.From.Name+"@"+c.Location)
		}
		parts = append(parts, fmt.Sprintf("%s[%s]+%d/%d", it.Symbol.Name, strings.Join(callers, ","), it.More, it.InChanged))
	}
	return strings.Join(parts, " ")
}

func isym(path, qual, name, kind string, start, end int, exported bool, parent string) codegraph.Symbol {
	return codegraph.Symbol{Layer: codegraph.BaseLayerID, ID: path + "#" + qual, Kind: kind, Name: name, QualName: qual,
		Signature: name, Path: path, Start: start, End: end, Exported: exported, Parent: parent}
}

// seedImpact adds to the base layer (over seed's worktrees, sessions and
// layers) two Go files with their callers in two more and a Python file:
//
//	imp/store.go  New 3-5; (*Store).Put 7-20 with the closure Put.func1
//	              10-13; helper 22-24 (unexported); type Store 26-28
//	imp/use.go    Use 3-8: calls New (4), Put (5), helper (6), refers to Store (7)
//	imp/other.go  Other 3-6: calls helper (4), Put (5)
//	imp/model.py  class Model 1-10 with save 3-5 and load 7-9; run 12-14
//	              calls save (13)
//
// Put.func1 calls helper (11).
func (e *graphEnv) seedImpact() {
	e.t.Helper()
	e.seed()
	ctx, base := e.ctx, codegraph.BaseLayerID
	store := "imp/store.go"
	newS := isym(store, "imp.New", "New", codegraph.SymbolFunction, 3, 5, true, "")
	put := isym(store, "imp.Store.Put", "Put", codegraph.SymbolMethod, 7, 20, true, "")
	closure := isym(store, "imp.Store.Put.func1", "func1", codegraph.SymbolFunction, 10, 13, false, put.ID)
	helper := isym(store, "imp.helper", "helper", codegraph.SymbolFunction, 22, 24, false, "")
	typ := isym(store, "imp.Store", "Store", codegraph.SymbolStruct, 26, 28, true, "")
	use := isym("imp/use.go", "imp.Use", "Use", codegraph.SymbolFunction, 3, 8, true, "")
	other := isym("imp/other.go", "imp.Other", "Other", codegraph.SymbolFunction, 3, 6, true, "")
	model := isym("imp/model.py", "model.Model", "Model", codegraph.SymbolClass, 1, 10, true, "")
	save := isym("imp/model.py", "model.Model.save", "save", codegraph.SymbolMethod, 3, 5, true, model.ID)
	load := isym("imp/model.py", "model.Model.load", "load", codegraph.SymbolMethod, 7, 9, true, model.ID)
	run := isym("imp/model.py", "model.run", "run", codegraph.SymbolFunction, 12, 14, true, "")
	for _, f := range []struct {
		path, lang, pkg string
		syms            []codegraph.Symbol
	}{
		{store, "go", "imp", []codegraph.Symbol{newS, put, closure, helper, typ}},
		{"imp/use.go", "go", "imp", []codegraph.Symbol{use}},
		{"imp/other.go", "go", "imp", []codegraph.Symbol{other}},
		{"imp/model.py", "python", "imp.model", []codegraph.Symbol{model, save, load, run}},
	} {
		e.must(e.g.ApplyFile(ctx, codegraph.FileFacts{
			File:        codegraph.File{Layer: base, Path: f.path, GitOID: oid1, Lang: f.lang, Package: f.pkg},
			PackageKind: codegraph.PackageKindPackage,
			Symbols:     f.syms,
		}))
	}
	ref := func(s codegraph.Symbol) codegraph.NodeRef { return codegraph.NodeRef{Layer: base, ID: s.ID} }
	edge := func(typ codegraph.EdgeType, from, to codegraph.Symbol, line int) codegraph.Edge {
		return codegraph.Edge{Type: typ, Layer: base, From: ref(from), To: ref(to), Confidence: codegraph.ConfidenceExact, Count: 1, Line: line}
	}
	e.must(e.g.PutEdges(ctx, base, []codegraph.NodeRef{ref(use)}, []codegraph.Edge{
		edge(codegraph.EdgeCalls, use, newS, 4), edge(codegraph.EdgeCalls, use, put, 5), edge(codegraph.EdgeCalls, use, helper, 6),
		edge(codegraph.EdgeReferences, use, typ, 7),
	}))
	e.must(e.g.PutEdges(ctx, base, []codegraph.NodeRef{ref(other)}, []codegraph.Edge{
		edge(codegraph.EdgeCalls, other, helper, 4), edge(codegraph.EdgeCalls, other, put, 5),
	}))
	e.must(e.g.PutEdges(ctx, base, []codegraph.NodeRef{ref(closure)}, []codegraph.Edge{edge(codegraph.EdgeCalls, closure, helper, 11)}))
	e.must(e.g.PutEdges(ctx, base, []codegraph.NodeRef{ref(run)}, []codegraph.Edge{edge(codegraph.EdgeCalls, run, save, 13)}))
}

// impact posts graph/impact and fails the test unless it answered 200.
func (e *graphEnv) impact(token string, body map[string]any) impactResult {
	e.t.Helper()
	var res impactResult
	status, env := e.post(token, "impact", body, &res)
	expect(e.t, "impact", status, env, 200, "")
	return res
}

func files(fs ...map[string]any) map[string]any { return map[string]any{"files": fs} }

func file(path string, ranges ...[2]int) map[string]any {
	return map[string]any{"path": path, "ranges": ranges}
}

func TestGraphImpact(t *testing.T) {
	graphBackends(t, func(t *testing.T, graphs codegraph.Opener) {
		e := newGraphEnv(t, graphs)
		e.seedImpact()

		for _, c := range []struct {
			what string
			body map[string]any
			want string
		}{
			// The method, not its type (the seed's T.M spans its line).
			{"method in its type", files(file("pkg/a.go", [2]int{12, 12})), "M[]+0/0"},
			// Line 8 is Put's own; line 11 is the closure's.
			{"method body", files(file("imp/store.go", [2]int{8, 8})), "Put[Other@imp/other.go:5,Use@imp/use.go:5]+0/0"},
			{"closure", files(file("imp/store.go", [2]int{11, 11})), "func1[]+0/0"},
			// A range covering the closure and Put's own lines is both.
			{"closure and its function", files(file("imp/store.go", [2]int{9, 11})), "Put[Other@imp/other.go:5,Use@imp/use.go:5]+0/0 func1[]+0/0"},
			// Exported first, then by callers outside the change; the
			// closure's call to helper is inside the change.
			{"order and callers in the change", files(file("imp/store.go", [2]int{23, 23}, [2]int{4, 4}, [2]int{8, 8})),
				"Put[Other@imp/other.go:5,Use@imp/use.go:5]+0/0 New[Use@imp/use.go:4]+0/0 helper[Other@imp/other.go:4,Use@imp/use.go:6]+0/1"},
			// A changed file's callers count in inChanged whether or not
			// its ranges touch a symbol.
			{"caller in a changed file", files(file("imp/store.go", [2]int{8, 8}), file("imp/use.go", [2]int{1, 1})), "Put[Other@imp/other.go:5]+0/1"},
			// Python: the method, not its class; the class's own line, the class.
			{"python method", files(file("imp/model.py", [2]int{4, 4})), "save[]+0/1"},
			{"python class", files(file("imp/model.py", [2]int{2, 2})), "Model[]+0/0"},
			// References and implementations are read by default.
			{"references", files(file("imp/store.go", [2]int{27, 27})), "Store[Use@imp/use.go:7]+0/0"},
			{"no range in a symbol", files(file("imp/store.go", [2]int{6, 6}), file("imp/use.go")), ""},
		} {
			res := e.impact(tokenAlice, c.body)
			if got := res.summary(); got != c.want || res.Status != "ready" || res.Truncated || len(res.Unindexed) != 0 {
				t.Errorf("%s: got %q (status %s, truncated %v, unindexed %v), want %q", c.what, got, res.Status, res.Truncated, res.Unindexed, c.want)
			}
		}

		// Relations narrow what is read.
		body := files(file("imp/store.go", [2]int{27, 27}))
		body["relations"] = []string{"callers"}
		if got := e.impact(tokenAlice, body).summary(); got != "Store[]+0/0" {
			t.Errorf("callers only: %q", got)
		}

		// Limit lists that many callers per symbol and counts the rest.
		body = files(file("imp/store.go", [2]int{4, 4}, [2]int{8, 8}, [2]int{23, 23}))
		body["limit"] = 1
		if got := e.impact(tokenAlice, body).summary(); got != "Put[Other@imp/other.go:5]+1/0 New[Use@imp/use.go:4]+0/0 helper[Other@imp/other.go:4]+1/1" {
			t.Errorf("limit 1: %q", got)
		}

		// A path with no file in the view is unindexed; a deleted file is
		// neither read nor unindexed.
		res := e.impact(tokenAlice, files(file("README.md", [2]int{1, 3}), file("imp/new.go", [2]int{1, 1}),
			map[string]any{"path": "imp/gone.go", "deleted": true}, file("imp/store.go", [2]int{4, 4})))
		if strings.Join(res.Unindexed, ",") != "README.md,imp/new.go" || res.summary() != "New[Use@imp/use.go:4]+0/0" {
			t.Errorf("unindexed: %v, items %q", res.Unindexed, res.summary())
		}

		// Alice's session view: her overlay hides the base's pkg/a.go.
		body = files(file("pkg/a.go", [2]int{3, 3}), file("imp/store.go", [2]int{4, 4}))
		body["view"] = map[string]any{"session_id": sessAlice}
		res = e.impact(tokenAlice, body)
		if !res.View.LocalEdits || res.summary() != "New[Use@imp/use.go:4]+0/0 AllocNew[]+0/0" {
			t.Errorf("session view %+v: %q", res.View, res.summary())
		}
	})
}

func TestGraphImpactPages(t *testing.T) {
	graphBackends(t, func(t *testing.T, graphs codegraph.Opener) {
		e := newGraphEnv(t, graphs)
		e.seedImpact()
		body := files(file("imp/store.go", [2]int{4, 4}, [2]int{8, 8}, [2]int{23, 23}, [2]int{27, 27}))
		whole := e.impact(tokenAlice, body).summary()
		if whole == "" || strings.Count(whole, " ") != 3 {
			t.Fatalf("whole answer %q", whole)
		}
		var pages []string
		cursor := ""
		for range 10 {
			b := files(file("imp/store.go", [2]int{4, 4}, [2]int{8, 8}, [2]int{23, 23}, [2]int{27, 27}))
			b["max_tokens"], b["cursor"] = 350, cursor
			res := e.impact(tokenAlice, b)
			if len(res.Items) == 0 {
				t.Fatalf("a page without items: %+v", res)
			}
			pages = append(pages, res.summary())
			if res.Next == "" {
				break
			}
			if !res.Truncated {
				t.Fatalf("next without truncated: %+v", res)
			}
			cursor = res.Next
		}
		if len(pages) < 2 || strings.Join(pages, " ") != whole {
			t.Fatalf("pages %q, want %q split over several", pages, whole)
		}

		// A cursor of another route is refused.
		b := files(file("imp/store.go", [2]int{4, 4}))
		b["cursor"] = cursorOf(t, e, "search")
		status, env := e.post(tokenAlice, "impact", b, nil)
		expect(t, "search cursor", status, env, 400, "invalid")
	})
}

// The edges one request reads are bounded: past maxImpactRows no further
// symbol is read and the answer says it is truncated.
func TestGraphImpactRowBudget(t *testing.T) {
	defer codeapi.SetMaxImpactRows(1)()
	e := newGraphEnv(t, memgraph.New())
	e.seedImpact()
	res := e.impact(tokenAlice, files(file("imp/store.go", [2]int{4, 4}, [2]int{8, 8}, [2]int{23, 23})))
	if got := res.summary(); got != "New[Use@imp/use.go:4]+0/0" || !res.Truncated || res.Next != "" {
		t.Fatalf("budget 1: %q, truncated %v, next %q", got, res.Truncated, res.Next)
	}
}

func TestGraphImpactRefusals(t *testing.T) {
	e := newGraphEnv(t, memgraph.New())
	e.seedImpact()

	many := make([]map[string]any, 101)
	for i := range many {
		many[i] = file(fmt.Sprintf("f%03d.go", i), [2]int{1, 1})
	}
	ranges := make([][2]int, 51)
	for i := range ranges {
		ranges[i] = [2]int{i + 1, i + 1}
	}
	withRelations := func(rel ...string) map[string]any {
		b := files(file("imp/store.go", [2]int{4, 4}))
		b["relations"] = rel
		return b
	}
	for _, c := range []struct {
		what string
		body any
	}{
		{"101 files", map[string]any{"files": many}},
		{"51 ranges", files(file("imp/store.go", ranges...))},
		{"51 ranges over a path named twice", files(file("imp/store.go", ranges[:50]...), file("imp/store.go", ranges[50]))},
		{"start after end", files(file("imp/store.go", [2]int{5, 4}))},
		{"start 0", files(file("imp/store.go", [2]int{0, 4}))},
		{"negative start", files(file("imp/store.go", [2]int{-1, 4}))},
		{"callees", withRelations("callees")},
		{"unknown relation", withRelations("callers", "friends")},
		{"bad path", files(file("../etc/passwd", [2]int{1, 1}))},
		{"absolute path", files(file("/etc/passwd", [2]int{1, 1}))},
		{"one number", map[string]any{"files": []any{map[string]any{"path": "a.go", "ranges": [][]int{{1}}}}}},
		{"unknown field", map[string]any{"files": []any{}, "depth": 2}},
	} {
		status, env := e.post(tokenAlice, "impact", c.body, nil)
		expect(t, c.what, status, env, 400, "invalid")
	}
	// 100 files with 50 ranges each are within the caps.
	ok := make([]map[string]any, 100)
	for i := range ok {
		ok[i] = file(fmt.Sprintf("f%03d.go", i), ranges[:50]...)
	}
	if res := e.impact(tokenAlice, map[string]any{"files": ok}); len(res.Unindexed) != 100 {
		t.Fatalf("100 files: %d unindexed", len(res.Unindexed))
	}

	// Another account's session gets the refusal neighbors gives.
	view := map[string]any{"session_id": sessAlice}
	nStatus, nEnv := e.post(tokenBob, "neighbors", map[string]any{"view": view, "id": "imp/store.go#imp.New", "relation": "callers"}, nil)
	b := files(file("imp/store.go", [2]int{4, 4}))
	b["view"] = view
	status, env := e.post(tokenBob, "impact", b, nil)
	expect(t, "bob with alice's session", status, env, 404, "not_found")
	if status != nStatus || env.kind() != nEnv.kind() || env.Error.Message != nEnv.Error.Message {
		t.Fatalf("impact refused with %d %s %q, neighbors with %d %s %q", status, env.kind(), env.Error.Message, nStatus, nEnv.kind(), nEnv.Error.Message)
	}
	// An unknown session too.
	b["view"] = map[string]any{"session_id": "sess-none"}
	status, env = e.post(tokenAlice, "impact", b, nil)
	expect(t, "unknown session", status, env, 404, "not_found")
}

func TestGraphImpactBeforeIndexing(t *testing.T) {
	e := newGraphEnv(t, memgraph.New())
	var res impactResult
	status, env := e.post(tokenAlice, "impact", files(file("imp/store.go", [2]int{4, 4}), map[string]any{"path": "imp/gone.go", "deleted": true}), &res)
	expect(t, "impact", status, env, 200, "")
	if res.Status != "empty" || len(res.Items) != 0 || strings.Join(res.Unindexed, ",") != "imp/store.go" {
		t.Fatalf("empty graph %s", env.Result)
	}
	if !strings.Contains(string(env.Result), `"items":[]`) {
		t.Fatalf("items should be an empty list: %s", env.Result)
	}
}
