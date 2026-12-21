package remotecode_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/codetest"
	"github.com/robbiebyrd/clued/mind-palace/code/remotecode"
	"github.com/robbiebyrd/clued/mind-palace/codegraph"
	"github.com/robbiebyrd/clued/mind-palace/codegraph/memgraph"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/codeapi"
)

// newGraphServer serves the code and graph routes over memgraph behind
// auth.Middleware, with a base layer of two Go files: b.go's B calls
// a.go's A.
func newGraphServer(t *testing.T) *httptest.Server {
	t.Helper()
	ctx := t.Context()
	st := newStores()
	graphs := memgraph.New()
	g, err := graphs.Open(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base := codegraph.BaseLayerID
	must(g.PutLayer(ctx, codegraph.Layer{ID: base, Kind: codegraph.LayerBase, Ref: "main", Commit: oid1, Updated: time.Now().UTC()}))
	sym := func(path, name string, start, end int) codegraph.Symbol {
		return codegraph.Symbol{Layer: base, ID: path + "#pkg." + name, Kind: codegraph.SymbolFunction, Name: name, QualName: "pkg." + name,
			Path: path, Start: start, End: end, Exported: true}
	}
	a, b := sym("a.go", "A", 3, 5), sym("b.go", "B", 3, 6)
	for _, s := range []codegraph.Symbol{a, b} {
		must(g.ApplyFile(ctx, codegraph.FileFacts{File: codegraph.File{Layer: base, Path: s.Path, Lang: "go", Package: "pkg"},
			PackageKind: codegraph.PackageKindPackage, Symbols: []codegraph.Symbol{s}}))
	}
	from, to := codegraph.NodeRef{Layer: base, ID: b.ID}, codegraph.NodeRef{Layer: base, ID: a.ID}
	must(g.PutEdges(ctx, base, []codegraph.NodeRef{from}, []codegraph.Edge{{Type: codegraph.EdgeCalls, Layer: base, From: from, To: to,
		Confidence: codegraph.ConfidenceExact, Count: 1, Line: 4}}))
	// The suite's account owns a worktree with sess-1 on it.
	must(st.get(project).PutWorktree(ctx, code.Worktree{ID: wt1, Owner: codetest.Owner, DefaultBranch: "main", Refs: []string{"main"}}))
	must(st.get(project).TouchSession(ctx, wt1, "sess-1", false))

	opts := codeapi.Options{Open: st.Open}
	mux := http.NewServeMux()
	codeapi.Mount(mux, opts)
	codeapi.MountGraph(mux, opts, codeapi.GraphOptions{Graphs: graphs})
	ts := httptest.NewServer(auth.Middleware(testTokens)(mux))
	t.Cleanup(ts.Close)
	return ts
}

func TestImpact(t *testing.T) {
	ctx := context.Background()
	ts := newGraphServer(t)
	s := newClient(t, ts.URL, tokenSuite, project)

	res, err := s.Impact(ctx, codeapi.ImpactBody{
		View:  &codeapi.ViewBody{SessionID: "sess-1"},
		Files: []codeapi.ImpactFile{{Path: "a.go", Ranges: [][2]int{{4, 4}}}, {Path: "README.md", Ranges: [][2]int{{1, 2}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != codeapi.StatusReady || len(res.Items) != 1 || len(res.Unindexed) != 1 || res.Unindexed[0] != "README.md" || res.Truncated {
		t.Fatalf("impact %+v", res)
	}
	it := res.Items[0]
	if it.Symbol.Name != "A" || it.Symbol.Location != "a.go:3-5" || len(it.Callers) != 1 || it.InChanged != 0 || it.More != 0 {
		t.Fatalf("item %+v", it)
	}
	if c := it.Callers[0]; c.From.Name != "B" || c.To.Name != "A" || c.Location != "b.go:4" || c.Relation != codegraph.RelCallers {
		t.Fatalf("caller %+v", c)
	}

	// A caller in a changed file is counted, not listed.
	res, err = s.Impact(ctx, codeapi.ImpactBody{Files: []codeapi.ImpactFile{{Path: "a.go", Ranges: [][2]int{{4, 4}}}, {Path: "b.go"}}})
	if err != nil || len(res.Items) != 1 || len(res.Items[0].Callers) != 0 || res.Items[0].InChanged != 1 {
		t.Fatalf("caller in the change: %+v, %v", res, err)
	}

	// The view's session unknown to the server, or another account's.
	for _, tok := range []string{tokenSuite, tokenOther} {
		_, err = newClient(t, ts.URL, tok, project).Impact(ctx, codeapi.ImpactBody{View: &codeapi.ViewBody{SessionID: map[string]string{
			tokenSuite: "sess-none", tokenOther: "sess-1"}[tok]}, Files: []codeapi.ImpactFile{{Path: "a.go"}}})
		if !errors.Is(err, remotecode.ErrUnknownSession) || !errors.Is(err, code.ErrNotFound) {
			t.Fatalf("%s: unknown session: %v", tok, err)
		}
	}

	// A bad range is the server's 400.
	_, err = s.Impact(ctx, codeapi.ImpactBody{Files: []codeapi.ImpactFile{{Path: "a.go", Ranges: [][2]int{{5, 4}}}}})
	if !errors.Is(err, code.ErrInvalid) || errors.Is(err, remotecode.ErrUnknownSession) {
		t.Fatalf("bad range: %v", err)
	}
	_, err = s.Impact(ctx, codeapi.ImpactBody{Files: []codeapi.ImpactFile{{Path: "a.go"}}, Relations: []string{"callees"}})
	if !errors.Is(err, code.ErrInvalid) {
		t.Fatalf("callees: %v", err)
	}
}

func TestImpactUnsupported(t *testing.T) {
	// A server without the graph routes.
	ts := newServer(t, newStores(), codeapi.Options{})
	_, err := newClient(t, ts.URL, tokenSuite, project).Impact(context.Background(), codeapi.ImpactBody{Files: []codeapi.ImpactFile{{Path: "a.go"}}})
	if !errors.Is(err, remotecode.ErrUnsupported) {
		t.Fatalf("no graph routes: %v", err)
	}
}
