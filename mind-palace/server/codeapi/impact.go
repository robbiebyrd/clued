package codeapi

// POST graph/impact: the symbols a set of changed line ranges touches and
// the callers they have outside the changed files, in one call (plan
// 0028-yf9, "graph/impact route"). It reads one outline per file and one
// depth-1 set of incoming edges per changed symbol and relation, under the
// same view, checks, token cap and cursor as neighbors.
//
// Over a view above the base (a branch or a session), it also reports the
// symbols the change deleted (story 0203-0ga): each changed file's outline
// is read a second time in codegraph.BaseView(), at its old path when it
// was renamed, and a base symbol whose kind and qualified name are in no
// changed file's outline in the view is a deletion candidate. Its incoming
// edges are read in the base view, and only the callers whose files are
// unchanged and still hold them in the view are listed: those still call
// something that is gone. The candidates share the symbol cap and the row
// budget with the changed symbols.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/codegraph"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// PathGraphImpact is the impact route's pattern, without its method.
const PathGraphImpact = Prefix + "/{project}/code/graph/impact"

// Limits of graph/impact.
const (
	// MaxImpactFiles bounds the files of a body.
	MaxImpactFiles = 100
	// MaxImpactRanges bounds the ranges of one file.
	MaxImpactRanges = 50
	// maxImpactSymbols bounds the changed and deleted symbols whose edges
	// are read, together; past it the answer is truncated (exported
	// symbols are kept first, then changed before deleted).
	maxImpactSymbols = 200
)

// maxImpactRows bounds the edges one request reads over all its symbols
// (each symbol reads at most codegraph.MaxLimit per relation), changed and
// deleted alike, plus one per caller file a deleted symbol's callers are
// checked in (an outline in the view): once it is reached no further
// symbol is read and the answer is truncated. A variable so tests can
// lower it.
var maxImpactRows = 20000

// cursorImpact is graph/impact's cursor tool.
const cursorImpact = "graph.impact"

// ImpactRelations are the relations graph/impact accepts, and reads when
// the body names none: the incoming edges that make another symbol depend
// on a changed one.
var ImpactRelations = []codegraph.Relation{codegraph.RelCallers, codegraph.RelReferences, codegraph.RelImplementations}

// ImpactBody is the body of POST graph/impact.
type ImpactBody struct {
	View  *ViewBody    `json:"view,omitempty"`
	Files []ImpactFile `json:"files"`
	// Relations default to ImpactRelations and may only name them.
	Relations []string `json:"relations,omitempty"`
	// Limit is the callers listed per changed symbol (codegraph's default
	// and cap); the others are counted in ImpactItem.More.
	Limit     int    `json:"limit,omitempty"`
	MaxTokens int    `json:"max_tokens,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
}

// ImpactFile is one changed file: its path in the view and the changed
// line ranges of its new content ([start, end], 1-based, inclusive). A
// deleted file has no symbols to read in the view; its callers still count
// as inside the change, and the base's symbols at its path are deletion
// candidates. OldPath is a renamed file's path at the base: the base's
// outline is read there, and its callers count as inside the change too.
type ImpactFile struct {
	Path    string   `json:"path"`
	OldPath string   `json:"oldPath,omitempty"`
	Ranges  [][2]int `json:"ranges,omitempty"`
	Deleted bool     `json:"deleted,omitempty"`
}

// ImpactItem is one changed symbol with its callers outside the changed
// files (the incoming edges of the body's relations, at depth 1). InChanged
// counts the callers inside the changed files, which are not listed; More
// counts those left out by the limit. Deleted marks a symbol of the base
// that the view no longer has: Symbol is the base's (its old path and
// lines), and Callers are the base's callers in unchanged files that the
// view still holds.
type ImpactItem struct {
	Symbol    SymbolLine     `json:"symbol"`
	Callers   []NeighborItem `json:"callers"`
	InChanged int            `json:"inChanged,omitempty"`
	More      int            `json:"more,omitempty"`
	Deleted   bool           `json:"deleted,omitempty"`
}

// ImpactResult is the answer of impact: the changed symbols (ImpactItem),
// exported first, then by their callers outside the change, most first;
// and the paths that have no file in the view.
type ImpactResult struct {
	Answer
	Items     []any    `json:"items"`
	Unindexed []string `json:"unindexed"`
	Truncated bool     `json:"truncated"`
	Next      string   `json:"next,omitempty"`
}

// impactQuery is a validated ImpactBody.
type impactQuery struct {
	files     []ImpactFile
	relations []codegraph.Relation
	// changed holds every path of the body, deleted ones and old paths
	// included.
	changed map[string]bool
	limit   int
}

// checkImpact validates the body: the caps, every path and range, and the
// relations. Files naming one path twice are merged.
func checkImpact(b ImpactBody) (impactQuery, error) {
	if len(b.Files) > MaxImpactFiles {
		return impactQuery{}, fmt.Errorf("%w: at most %d files", codegraph.ErrInvalid, MaxImpactFiles)
	}
	q := impactQuery{changed: map[string]bool{}, limit: codegraph.EffectiveLimit(b.Limit)}
	at := map[string]int{}
	for _, f := range b.Files {
		if !code.ValidPath(f.Path) {
			return impactQuery{}, fmt.Errorf("%w: path %q", codegraph.ErrInvalid, f.Path)
		}
		if f.OldPath == f.Path {
			f.OldPath = ""
		}
		if f.OldPath != "" && !code.ValidPath(f.OldPath) {
			return impactQuery{}, fmt.Errorf("%w: old path %q of %s", codegraph.ErrInvalid, f.OldPath, f.Path)
		}
		if len(f.Ranges) > MaxImpactRanges {
			return impactQuery{}, fmt.Errorf("%w: at most %d ranges in %s", codegraph.ErrInvalid, MaxImpactRanges, f.Path)
		}
		for _, r := range f.Ranges {
			if r[0] < 1 || r[0] > r[1] {
				return impactQuery{}, fmt.Errorf("%w: range [%d, %d] of %s: lines start at 1 and a range at its start", codegraph.ErrInvalid, r[0], r[1], f.Path)
			}
		}
		q.changed[f.Path] = true
		if f.OldPath != "" {
			q.changed[f.OldPath] = true
		}
		if i, ok := at[f.Path]; ok {
			if o := q.files[i].OldPath; o != "" && f.OldPath != "" && o != f.OldPath {
				return impactQuery{}, fmt.Errorf("%w: %s named with two old paths", codegraph.ErrInvalid, f.Path)
			}
			q.files[i].OldPath = cmp.Or(q.files[i].OldPath, f.OldPath)
			q.files[i].Ranges = append(q.files[i].Ranges, f.Ranges...)
			q.files[i].Deleted = q.files[i].Deleted && f.Deleted
			// The cap holds for a path however many times it is named.
			if len(q.files[i].Ranges) > MaxImpactRanges {
				return impactQuery{}, fmt.Errorf("%w: at most %d ranges in %s", codegraph.ErrInvalid, MaxImpactRanges, f.Path)
			}
			continue
		}
		at[f.Path] = len(q.files)
		q.files = append(q.files, ImpactFile{Path: f.Path, OldPath: f.OldPath, Ranges: slices.Clone(f.Ranges), Deleted: f.Deleted})
	}
	for _, r := range b.Relations {
		rel := codegraph.Relation(r)
		if !slices.Contains(ImpactRelations, rel) {
			return impactQuery{}, fmt.Errorf("%w: relation %q (impact reads callers, references and implementations)", codegraph.ErrInvalid, r)
		}
		if !slices.Contains(q.relations, rel) {
			q.relations = append(q.relations, rel)
		}
	}
	if len(q.relations) == 0 {
		q.relations = ImpactRelations
	}
	return q, nil
}

// impact: the changed symbols of the body's files and ranges with their
// callers outside the change.
func (ga *graphAPI) impact(w http.ResponseWriter, r *http.Request, req *request) {
	var b ImpactBody
	if !ga.readJSON(w, r, &b) {
		return
	}
	q, err := checkImpact(b)
	if err != nil {
		writeGraphError(w, err, "")
		return
	}
	cur, err := query.DecodeCursor(b.Cursor, cursorImpact)
	if err != nil {
		writeGraphError(w, err, "")
		return
	}
	gr, ok := ga.open(w, r, req, b.View)
	if !ok {
		return
	}
	res := ImpactResult{Answer: gr.answer, Items: []any{}, Unindexed: []string{}}
	var items []ImpactItem
	if gr.ready {
		ctx := r.Context()
		now, err := changedSymbols(ctx, gr, q.files)
		if err != nil {
			writeGraphError(w, err, "")
			return
		}
		res.Unindexed = now.unindexed
		gone, err := deletedSymbols(ctx, gr, q.files, now)
		if err != nil {
			writeGraphError(w, err, "")
			return
		}
		targets := make([]impactTarget, 0, len(now.changed)+len(gone))
		for _, s := range now.changed {
			targets = append(targets, impactTarget{sym: s})
		}
		for _, s := range gone {
			targets = append(targets, impactTarget{sym: s, deleted: true})
		}
		// Exported symbols are read first, so the caps drop unexported
		// ones; changed and deleted symbols share them.
		slices.SortStableFunc(targets, func(a, b impactTarget) int { return exportedFirst(a.sym.Exported, b.sym.Exported) })
		if len(targets) > maxImpactSymbols {
			targets, res.Truncated = targets[:maxImpactSymbols], true
		}
		var short bool
		items, short, err = impactItems(ctx, gr, q, targets)
		if err != nil {
			writeGraphError(w, err, "")
			return
		}
		res.Truncated = res.Truncated || short
	} else {
		// Nothing is indexed: no path has a file in the view.
		for _, f := range q.files {
			if !f.Deleted {
				res.Unindexed = append(res.Unindexed, f.Path)
			}
		}
	}
	rest := struct {
		Answer
		Unindexed []string
	}{res.Answer, res.Unindexed}
	var cut bool
	res.Items, cut, res.Next = fitList(generic(items), cur.Offset, query.Budget(b.MaxTokens, DefaultGraphTokens), rest, cursorImpact)
	res.Truncated = res.Truncated || cut
	httpapi.WriteResult(w, http.StatusOK, res)
}

// symbolKey is what a symbol is matched on between the base and a view:
// its kind and qualified name (its name when it has none). Ids are not
// compared, so a symbol in a renamed file is the same symbol.
type symbolKey struct{ kind, name string }

func keyOf(s codegraph.Symbol) symbolKey { return symbolKey{s.Kind, cmp.Or(s.QualName, s.Name)} }

// viewSymbols is what changedSymbols read in the view: the changed
// symbols, in file and line order; the paths with no file in the view; the
// keys of every symbol the changed files hold in the view; and the paths
// whose file the view holds and parsed (their deletions can be told).
type viewSymbols struct {
	changed   []codegraph.Symbol
	unindexed []string
	present   map[symbolKey]bool
	known     map[string]bool
}

// changedSymbols reads each file's outline in the view: the symbols its
// ranges change, and what the view holds of the changed files. A deleted
// file is read only for what the view still holds of it (an index behind
// the deletion); it changes nothing and is never unindexed.
func changedSymbols(ctx context.Context, gr *graphRequest, files []ImpactFile) (viewSymbols, error) {
	vs := viewSymbols{unindexed: []string{}, present: map[symbolKey]bool{}, known: map[string]bool{}}
	for _, f := range files {
		outs, err := gr.graph.Outline(ctx, gr.view, codegraph.OutlineQuery{Path: f.Path})
		if err != nil && !errors.Is(err, codegraph.ErrNotFound) {
			return viewSymbols{}, err
		}
		if len(outs) == 0 {
			if !f.Deleted {
				vs.unindexed = append(vs.unindexed, f.Path)
			}
			continue
		}
		// One visible file per path; were there several, the highest
		// layer's (Outline orders them lowest first) is the one in effect.
		top := outs[len(outs)-1]
		walkOutline(top.Symbols, func(s codegraph.Symbol) { vs.present[keyOf(s)] = true })
		vs.known[f.Path] = !top.File.ParseError
		if !f.Deleted {
			vs.changed = append(vs.changed, touched(top.Symbols, f.Ranges)...)
		}
	}
	return vs, nil
}

// deletedSymbols is the deletion candidates of a view above the base: for
// each changed file whose state in the view is known (deleted, or held and
// parsed), the symbols of the base's outline at its old path (its path when
// not renamed) whose key no changed file holds in the view. A path is read
// once. Over the base view alone nothing is gone, and nothing is read.
func deletedSymbols(ctx context.Context, gr *graphRequest, files []ImpactFile, vs viewSymbols) ([]codegraph.Symbol, error) {
	if len(gr.view) < 2 || !gr.view.Has(codegraph.BaseLayerID) {
		return nil, nil
	}
	var gone []codegraph.Symbol
	read := map[string]bool{}
	for _, f := range files {
		if !f.Deleted && !vs.known[f.Path] {
			// Unindexed or unparsed in the view: what it lost is unknown.
			continue
		}
		old := cmp.Or(f.OldPath, f.Path)
		if read[old] {
			continue
		}
		read[old] = true
		outs, err := gr.graph.Outline(ctx, codegraph.BaseView(), codegraph.OutlineQuery{Path: old})
		if err != nil && !errors.Is(err, codegraph.ErrNotFound) {
			return nil, err
		}
		if len(outs) == 0 {
			// Added by the change, or not in the base's index.
			continue
		}
		walkOutline(outs[len(outs)-1].Symbols, func(s codegraph.Symbol) {
			if !vs.present[keyOf(s)] {
				gone = append(gone, s)
			}
		})
	}
	return gone, nil
}

// walkOutline calls fn for each symbol of the trees, parents first.
func walkOutline(nodes []codegraph.OutlineNode, fn func(codegraph.Symbol)) {
	for _, n := range nodes {
		fn(n.Symbol)
		walkOutline(n.Children, fn)
	}
}

// touched walks a file's symbol trees and returns the symbols a range
// changes: those whose own lines (their span minus their children's) meet
// a range, so a range inside a method is the method's and not its type's,
// and a range inside a closure is the closure's alone.
func touched(nodes []codegraph.OutlineNode, ranges [][2]int) []codegraph.Symbol {
	var out []codegraph.Symbol
	var walk func(nodes []codegraph.OutlineNode)
	walk = func(nodes []codegraph.OutlineNode) {
		for _, n := range nodes {
			if ownLinesMeet(n, ranges) {
				out = append(out, n.Symbol)
			}
			walk(n.Children)
		}
	}
	walk(nodes)
	return out
}

// ownLinesMeet reports whether a range meets a line of n's span that none
// of its children covers.
func ownLinesMeet(n codegraph.OutlineNode, ranges [][2]int) bool {
	s := n.Symbol
	if s.Start < 1 {
		return false
	}
	end := max(s.End, s.Start)
	kids := make([][2]int, 0, len(n.Children))
	for _, c := range n.Children {
		if c.Symbol.Start >= 1 {
			kids = append(kids, [2]int{c.Symbol.Start, max(c.Symbol.End, c.Symbol.Start)})
		}
	}
	slices.SortFunc(kids, func(a, b [2]int) int { return cmp.Compare(a[0], b[0]) })
	for _, r := range ranges {
		lo, hi := max(r[0], s.Start), min(r[1], end)
		if lo > hi {
			continue
		}
		// Advance lo past the children that cover it; a line left over is
		// the symbol's own.
		for _, k := range kids {
			if k[0] > lo {
				break
			}
			lo = max(lo, k[1]+1)
		}
		if lo <= hi {
			return true
		}
	}
	return false
}

// impactTarget is a symbol whose incoming edges impact reads: a changed
// one, read in the view, or a deleted one, read in the base view.
type impactTarget struct {
	sym     codegraph.Symbol
	deleted bool
}

// impactItems reads each symbol's incoming edges of the query's relations
// at depth 1 (a deleted symbol's in the base view, its callers then kept
// when the view still holds them, unchanged) and orders the items:
// exported first, then by their callers outside the change, most first,
// then as given. It stops reading once maxImpactRows rows were read (the
// edges, and one per caller file checked in the view), and then reports
// short.
func impactItems(ctx context.Context, gr *graphRequest, q impactQuery, targets []impactTarget) ([]ImpactItem, bool, error) {
	type ranked struct {
		item    ImpactItem
		outside int
	}
	list := make([]ranked, 0, len(targets))
	seen := map[codegraph.NodeRef]bool{}
	read, short := 0, false
	// held caches, per path, the symbol ids the view holds there (nil:
	// the view holds no file at the path).
	held := map[string]map[string]bool{}
	stillCalls := func(row codegraph.NeighborRow) (bool, error) {
		path := cmp.Or(row.Path, row.From.Path)
		ids, ok := held[path]
		if !ok {
			read++
			outs, err := gr.graph.Outline(ctx, gr.view, codegraph.OutlineQuery{Path: path})
			if err != nil && !errors.Is(err, codegraph.ErrNotFound) {
				return false, err
			}
			if len(outs) > 0 {
				ids = map[string]bool{}
				walkOutline(outs[len(outs)-1].Symbols, func(s codegraph.Symbol) { ids[s.ID] = true })
			}
			held[path] = ids
		}
		return ids != nil && (row.From.ID == "" || ids[row.From.ID]), nil
	}
	for _, t := range targets {
		s := t.sym
		ref := codegraph.NodeRef{Layer: s.Layer, ID: s.ID}
		if seen[ref] {
			continue
		}
		if read >= maxImpactRows {
			short = true
			break
		}
		seen[ref] = true
		view := gr.view
		if t.deleted {
			view = codegraph.BaseView()
		}
		rows, err := incoming(ctx, gr.graph, view, s.ID, q.relations)
		if errors.Is(err, codegraph.ErrNotFound) {
			// Gone since the outline was read (the indexer moved on).
			continue
		}
		if err != nil {
			return nil, false, err
		}
		read += len(rows)
		it := ImpactItem{Symbol: SymbolLine{ID: s.ID, Kind: s.Kind, Name: s.Name, Signature: s.Signature,
			Location: location(s.Path, s.Start, s.End), Exported: s.Exported}, Callers: []NeighborItem{}, Deleted: t.deleted}
		var outside []NeighborItem
		for _, row := range rows {
			if q.changed[cmp.Or(row.Path, row.From.Path)] {
				it.InChanged++
				continue
			}
			if t.deleted {
				ok, err := stillCalls(row)
				if err != nil {
					return nil, false, err
				}
				if !ok {
					// The view no longer has the caller: nothing breaks.
					continue
				}
			}
			outside = append(outside, NeighborItem{NeighborRow: row, Location: location(row.Path, row.Line, row.Line)})
		}
		slices.SortStableFunc(outside, func(a, b NeighborItem) int {
			return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line), cmp.Compare(a.From.ID, b.From.ID),
				cmp.Compare(a.Type, b.Type))
		})
		n := min(len(outside), q.limit)
		it.Callers = append(it.Callers, outside[:n]...)
		it.More = len(outside) - n
		list = append(list, ranked{item: it, outside: len(outside)})
	}
	slices.SortStableFunc(list, func(a, b ranked) int {
		return cmp.Or(exportedFirst(a.item.Symbol.Exported, b.item.Symbol.Exported), cmp.Compare(b.outside, a.outside))
	})
	items := make([]ImpactItem, 0, len(list))
	for _, r := range list {
		items = append(items, r.item)
	}
	return items, short, nil
}

// incoming reads a symbol's incoming edges of each relation at depth 1 in
// a view (at most codegraph.MaxLimit per relation).
func incoming(ctx context.Context, g codegraph.Graph, view codegraph.View, id string, relations []codegraph.Relation) ([]codegraph.NeighborRow, error) {
	var rows []codegraph.NeighborRow
	for _, rel := range relations {
		rs, err := g.Neighbors(ctx, view, codegraph.NeighborQuery{ID: id, Relation: rel, Depth: 1, Limit: codegraph.MaxLimit})
		if err != nil {
			return nil, err
		}
		rows = append(rows, rs...)
	}
	return rows, nil
}

// exportedFirst orders exported before unexported.
func exportedFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}
