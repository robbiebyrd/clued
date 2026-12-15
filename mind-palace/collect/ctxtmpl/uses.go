package ctxtmpl

import (
	"fmt"
	"sort"
	"strings"
	"text/template"
	tparse "text/template/parse"
)

// varsField is the root field that holds the caller's variables; it is not a
// source.
const varsField = "Vars"

// parseBody parses the body with the shared functions and a stand-in for
// section, which only the renderer gives a meaning.
func (t *Template) parseBody(section func(string) string) (*template.Template, error) {
	return template.New(t.Name).Funcs(funcMap(t.now, section)).Option("missingkey=zero").Parse(t.Body)
}

// Uses returns the fields of the data root the template needs: those of
// fields it reads, then the root names it reads that are not among fields
// (a source this binary does not know). The front matter's sources win over
// what the body reads. When the body hands the root itself to a function, a
// variable or another template, every field counts as used.
func (t *Template) Uses(fields []string) ([]string, error) {
	u, err := t.bodyRoots()
	if err != nil {
		return nil, err
	}
	if len(t.Sources) > 0 {
		u.roots, u.all = t.Sources, false
	}
	return resolveRoots(fields, u.roots, u.all), nil
}

func resolveRoots(fields, roots []string, all bool) []string {
	if all {
		return append([]string(nil), fields...)
	}
	var known, unknown []string
	seenKnown := map[string]bool{}
	seenUnknown := map[string]bool{}
	for _, r := range roots {
		if f, ok := matchField(fields, r); ok {
			if !seenKnown[f] {
				seenKnown[f] = true
				known = append(known, f)
			}
		} else if !seenUnknown[strings.ToLower(r)] {
			seenUnknown[strings.ToLower(r)] = true
			unknown = append(unknown, r)
		}
	}
	sort.Strings(known)
	sort.Strings(unknown)
	return append(known, unknown...)
}

func matchField(fields []string, name string) (string, bool) {
	for _, f := range fields {
		if strings.EqualFold(f, name) {
			return f, true
		}
	}
	return "", false
}

// usage is what a walk of the body found.
type usage struct {
	roots  []string
	all    bool
	chains map[string][][]string // root name -> field chains read under it
}

// maxRangeDepth bounds how deep ranges may nest.
const maxRangeDepth = 3

// bodyRoots walks the parse tree for the root fields it reads and refuses
// the constructs that could run away: a range over anything but a data
// field or a variable derived from one, ranges nested deeper than
// maxRangeDepth, and a template call inside a definition (recursion).
func (t *Template) bodyRoots() (usage, error) {
	tpl, err := t.parseBody(func(string) string { return "" })
	if err != nil {
		return usage{}, err
	}
	w := &walker{seen: map[string]bool{}, chains: map[string][][]string{}, okVars: map[string]bool{}}
	for _, tt := range tpl.Templates() {
		if tt.Tree == nil || tt.Tree.Root == nil {
			continue
		}
		main := tt.Name() == tpl.Name()
		w.inDefine = !main
		w.list(tt.Tree.Root, dotctx{root: main}, 0)
	}
	if w.err != "" {
		return usage{}, fmt.Errorf("template %q: %s", t.Name, w.err)
	}
	return usage{roots: w.roots, all: w.all, chains: w.chains}, nil
}

// dotctx says what "." is at a node: the data root, or the value at prefix
// (a chain of fields from the root), or something else.
type dotctx struct {
	root   bool
	prefix []string
}

type walker struct {
	roots    []string
	seen     map[string]bool
	chains   map[string][][]string
	all      bool
	err      string
	inDefine bool
	okVars   map[string]bool // variables known to hold data, safe to range over
}

func (w *walker) fail(msg string) {
	if w.err == "" {
		w.err = msg
	}
}

func (w *walker) add(name string) {
	if name == varsField || w.seen[name] {
		return
	}
	w.seen[name] = true
	w.roots = append(w.roots, name)
}

func (w *walker) chain(c []string) {
	if len(c) == 0 || c[0] == varsField {
		return
	}
	w.add(c[0])
	if len(c) > 1 {
		w.chains[c[0]] = append(w.chains[c[0]], c[1:])
	}
}

func (w *walker) list(l *tparse.ListNode, dc dotctx, depth int) {
	if l == nil {
		return
	}
	for _, n := range l.Nodes {
		w.node(n, dc, depth)
	}
}

func (w *walker) node(n tparse.Node, dc dotctx, depth int) {
	switch n := n.(type) {
	case *tparse.ActionNode:
		w.pipe(n.Pipe, dc)
	case *tparse.IfNode:
		w.pipe(n.Pipe, dc)
		w.list(n.List, dc, depth)
		w.list(n.ElseList, dc, depth)
	case *tparse.WithNode:
		w.pipe(n.Pipe, dc)
		w.list(n.List, w.inner(n.Pipe, dc), depth)
		w.list(n.ElseList, dc, depth)
	case *tparse.RangeNode:
		if depth+1 > maxRangeDepth {
			w.fail(fmt.Sprintf("ranges nest deeper than %d", maxRangeDepth))
		}
		if !w.rangeable(n.Pipe) {
			w.fail("range is allowed only over a data field or a variable derived from one")
		}
		w.pipe(n.Pipe, dc)
		for _, d := range n.Pipe.Decl {
			w.okVars[d.Ident[0]] = true // an index or an element of data
		}
		w.list(n.List, w.inner(n.Pipe, dc), depth+1)
		w.list(n.ElseList, dc, depth)
	case *tparse.TemplateNode:
		if w.inDefine {
			w.fail("a template definition may not call another template")
		}
		w.pipe(n.Pipe, dc)
	case *tparse.ListNode:
		w.list(n, dc, depth)
	}
}

// fieldArg returns the single argument of a pipeline that is one command
// with one argument.
func singleArg(p *tparse.PipeNode) tparse.Node {
	if p == nil || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 1 {
		return nil
	}
	return p.Cmds[0].Args[0]
}

// rangeable reports whether a range may iterate the pipeline.
func (w *walker) rangeable(p *tparse.PipeNode) bool {
	switch a := singleArg(p).(type) {
	case *tparse.FieldNode, *tparse.DotNode:
		return true
	case *tparse.ChainNode:
		_, ok := a.Node.(*tparse.DotNode)
		return ok
	case *tparse.VariableNode:
		return a.Ident[0] == "$" || w.okVars[a.Ident[0]]
	}
	return false
}

// inner is the dot inside a with or range over the pipeline.
func (w *walker) inner(p *tparse.PipeNode, dc dotctx) dotctx {
	switch a := singleArg(p).(type) {
	case *tparse.DotNode:
		return dc
	case *tparse.FieldNode:
		if dc.root {
			return dotctx{prefix: append([]string(nil), a.Ident...)}
		}
		if dc.prefix != nil {
			return dotctx{prefix: append(append([]string(nil), dc.prefix...), a.Ident...)}
		}
	case *tparse.VariableNode:
		if a.Ident[0] == "$" && len(a.Ident) > 1 {
			return dotctx{prefix: append([]string(nil), a.Ident[1:]...)}
		}
	}
	return dotctx{}
}

func (w *walker) pipe(p *tparse.PipeNode, dc dotctx) {
	if p == nil {
		return
	}
	for _, c := range p.Cmds {
		for _, a := range c.Args {
			w.arg(a, dc)
		}
	}
	// A variable holds data only when it is declared from a field or another
	// such variable; anything else (a number, a function's result) does not.
	for _, d := range p.Decl {
		ok := false
		switch a := singleArg(p).(type) {
		case *tparse.FieldNode:
			ok = true
		case *tparse.VariableNode:
			ok = a.Ident[0] == "$" || w.okVars[a.Ident[0]]
		}
		if p.IsAssign {
			ok = ok && w.okVars[d.Ident[0]]
		}
		w.okVars[d.Ident[0]] = ok
	}
}

func (w *walker) arg(a tparse.Node, dc dotctx) {
	switch a := a.(type) {
	case *tparse.FieldNode:
		switch {
		case dc.root:
			w.chain(a.Ident)
		case dc.prefix != nil:
			w.chain(append(append([]string(nil), dc.prefix...), a.Ident...))
		}
	case *tparse.VariableNode:
		switch {
		case a.Ident[0] == "$" && len(a.Ident) == 1:
			w.all = true
		case a.Ident[0] == "$":
			w.chain(a.Ident[1:])
		}
	case *tparse.DotNode:
		if dc.root {
			w.all = true
		}
	case *tparse.ChainNode:
		w.arg(a.Node, dc)
	case *tparse.PipeNode:
		w.pipe(a, dc)
	}
}
