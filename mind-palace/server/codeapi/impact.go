package codeapi

// POST graph/impact: the symbols a set of changed line ranges touches and
// the callers they have outside the changed files, in one call (plan
// 0028-yf9, "graph/impact route"). It reads one outline per file and one
// depth-1 set of incoming edges per changed symbol and relation, under the
// same view, checks, token cap and cursor as neighbors.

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
	// maxImpactSymbols bounds the changed symbols whose edges are read;
	// past it the answer is truncated (exported symbols are kept first).
	maxImpactSymbols = 200
)

// maxImpactRows bounds the edges one request reads over all its symbols
// (each symbol reads at most codegraph.MaxLimit per relation): once it is
// reached no further symbol is read and the answer is truncated. A
// variable so tests can lower it.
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
// deleted file has no symbols to read; its callers still count as inside
// the change.
type ImpactFile struct {
	Path    string   `json:"path"`
	Ranges  [][2]int `json:"ranges,omitempty"`
	Deleted bool     `json:"deleted,omitempty"`
}

// ImpactItem is one changed symbol with its callers outside the changed
// files (the incoming edges of the body's relations, at depth 1). InChanged
// counts the callers inside the changed files, which are not listed; More
// counts those left out by the limit.
type ImpactItem struct {
	Symbol    SymbolLine     `json:"symbol"`
	Callers   []NeighborItem `json:"callers"`
	InChanged int            `json:"inChanged,omitempty"`
	More      int            `json:"more,omitempty"`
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
	// changed holds every path of the body, deleted ones included.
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
		if len(f.Ranges) > MaxImpactRanges {
			return impactQuery{}, fmt.Errorf("%w: at most %d ranges in %s", codegraph.ErrInvalid, MaxImpactRanges, f.Path)
		}
		for _, r := range f.Ranges {
			if r[0] < 1 || r[0] > r[1] {
				return impactQuery{}, fmt.Errorf("%w: range [%d, %d] of %s: lines start at 1 and a range at its start", codegraph.ErrInvalid, r[0], r[1], f.Path)
			}
		}
		q.changed[f.Path] = true
		if i, ok := at[f.Path]; ok {
			q.files[i].Ranges = append(q.files[i].Ranges, f.Ranges...)
			q.files[i].Deleted = q.files[i].Deleted && f.Deleted
			// The cap holds for a path however many times it is named.
			if len(q.files[i].Ranges) > MaxImpactRanges {
				return impactQuery{}, fmt.Errorf("%w: at most %d ranges in %s", codegraph.ErrInvalid, MaxImpactRanges, f.Path)
			}
			continue
		}
		at[f.Path] = len(q.files)
		q.files = append(q.files, ImpactFile{Path: f.Path, Ranges: slices.Clone(f.Ranges), Deleted: f.Deleted})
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
		changed, unindexed, err := changedSymbols(ctx, gr, q.files)
		if err != nil {
			writeGraphError(w, err, "")
			return
		}
		res.Unindexed = unindexed
		// Exported symbols are read first, so the caps drop unexported ones.
		slices.SortStableFunc(changed, func(a, b codegraph.Symbol) int { return exportedFirst(a.Exported, b.Exported) })
		if len(changed) > maxImpactSymbols {
			changed, res.Truncated = changed[:maxImpactSymbols], true
		}
		var short bool
		items, short, err = impactItems(ctx, gr, q, changed)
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

// changedSymbols reads each file's outline in the view and returns the
// symbols its ranges change, in file and line order, and the paths with no
// file in the view. Deleted files are not read.
func changedSymbols(ctx context.Context, gr *graphRequest, files []ImpactFile) ([]codegraph.Symbol, []string, error) {
	var changed []codegraph.Symbol
	unindexed := []string{}
	for _, f := range files {
		if f.Deleted {
			continue
		}
		outs, err := gr.graph.Outline(ctx, gr.view, codegraph.OutlineQuery{Path: f.Path})
		if errors.Is(err, codegraph.ErrNotFound) {
			unindexed = append(unindexed, f.Path)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if len(outs) == 0 {
			unindexed = append(unindexed, f.Path)
			continue
		}
		// One visible file per path; were there several, the highest
		// layer's (Outline orders them lowest first) is the one in effect.
		changed = append(changed, touched(outs[len(outs)-1].Symbols, f.Ranges)...)
	}
	return changed, unindexed, nil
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

// impactItems reads each changed symbol's incoming edges of the query's
// relations at depth 1 and orders the items: exported first, then by
// their callers outside the change, most first, then as changed. It stops
// reading once maxImpactRows edges were read, and then reports short.
func impactItems(ctx context.Context, gr *graphRequest, q impactQuery, changed []codegraph.Symbol) ([]ImpactItem, bool, error) {
	type ranked struct {
		item    ImpactItem
		outside int
	}
	list := make([]ranked, 0, len(changed))
	seen := map[codegraph.NodeRef]bool{}
	read, short := 0, false
	for _, s := range changed {
		ref := codegraph.NodeRef{Layer: s.Layer, ID: s.ID}
		if seen[ref] {
			continue
		}
		if read >= maxImpactRows {
			short = true
			break
		}
		seen[ref] = true
		rows, err := incoming(ctx, gr, s.ID, q.relations)
		if errors.Is(err, codegraph.ErrNotFound) {
			// Gone since the outline was read (the indexer moved on).
			continue
		}
		if err != nil {
			return nil, false, err
		}
		read += len(rows)
		it := ImpactItem{Symbol: SymbolLine{ID: s.ID, Kind: s.Kind, Name: s.Name, Signature: s.Signature,
			Location: location(s.Path, s.Start, s.End), Exported: s.Exported}, Callers: []NeighborItem{}}
		var outside []NeighborItem
		for _, row := range rows {
			if q.changed[cmp.Or(row.Path, row.From.Path)] {
				it.InChanged++
				continue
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

// incoming reads a symbol's incoming edges of each relation at depth 1
// (at most codegraph.MaxLimit per relation).
func incoming(ctx context.Context, gr *graphRequest, id string, relations []codegraph.Relation) ([]codegraph.NeighborRow, error) {
	var rows []codegraph.NeighborRow
	for _, rel := range relations {
		rs, err := gr.graph.Neighbors(ctx, gr.view, codegraph.NeighborQuery{ID: id, Relation: rel, Depth: 1, Limit: codegraph.MaxLimit})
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
