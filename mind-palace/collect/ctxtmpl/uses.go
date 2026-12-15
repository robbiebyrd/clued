package ctxtmpl

import (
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
	roots, all, err := t.bodyRoots()
	if err != nil {
		return nil, err
	}
	if len(t.Sources) > 0 {
		roots, all = t.Sources, false
	}
	return resolveRoots(fields, roots, all), nil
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

// bodyRoots walks the parse tree for the root fields it reads.
func (t *Template) bodyRoots() (roots []string, all bool, err error) {
	tpl, err := t.parseBody(func(string) string { return "" })
	if err != nil {
		return nil, false, err
	}
	if tpl.Tree == nil || tpl.Tree.Root == nil {
		return nil, false, nil
	}
	w := &walker{seen: map[string]bool{}}
	w.list(tpl.Tree.Root, true)
	return w.roots, w.all, nil
}

// walker finds root fields. dotRoot says whether "." is the data root at the
// node being visited: inside with and range over a field it is not.
type walker struct {
	roots []string
	seen  map[string]bool
	all   bool
}

func (w *walker) add(name string) {
	if name == varsField || w.seen[name] {
		return
	}
	w.seen[name] = true
	w.roots = append(w.roots, name)
}

func (w *walker) list(l *tparse.ListNode, dotRoot bool) {
	if l == nil {
		return
	}
	for _, n := range l.Nodes {
		w.node(n, dotRoot)
	}
}

func (w *walker) node(n tparse.Node, dotRoot bool) {
	switch n := n.(type) {
	case *tparse.ActionNode:
		w.pipe(n.Pipe, dotRoot)
	case *tparse.IfNode:
		w.pipe(n.Pipe, dotRoot)
		w.list(n.List, dotRoot)
		w.list(n.ElseList, dotRoot)
	case *tparse.WithNode:
		w.pipe(n.Pipe, dotRoot)
		w.list(n.List, dotRoot && pipeIsDot(n.Pipe))
		w.list(n.ElseList, dotRoot)
	case *tparse.RangeNode:
		w.pipe(n.Pipe, dotRoot)
		w.list(n.List, dotRoot && pipeIsDot(n.Pipe))
		w.list(n.ElseList, dotRoot)
	case *tparse.TemplateNode:
		w.pipe(n.Pipe, dotRoot)
	case *tparse.ListNode:
		w.list(n, dotRoot)
	}
}

// pipeIsDot reports whether the pipeline yields the dot itself.
func pipeIsDot(p *tparse.PipeNode) bool {
	if p == nil || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 1 {
		return false
	}
	_, ok := p.Cmds[0].Args[0].(*tparse.DotNode)
	return ok
}

func (w *walker) pipe(p *tparse.PipeNode, dotRoot bool) {
	if p == nil {
		return
	}
	for _, c := range p.Cmds {
		for _, a := range c.Args {
			w.arg(a, dotRoot)
		}
	}
}

func (w *walker) arg(a tparse.Node, dotRoot bool) {
	switch a := a.(type) {
	case *tparse.FieldNode:
		if dotRoot && len(a.Ident) > 0 {
			w.add(a.Ident[0])
		}
	case *tparse.VariableNode:
		switch {
		case a.Ident[0] == "$" && len(a.Ident) == 1:
			w.all = true
		case a.Ident[0] == "$":
			w.add(a.Ident[1])
		}
	case *tparse.DotNode:
		if dotRoot {
			w.all = true
		}
	case *tparse.ChainNode:
		w.arg(a.Node, dotRoot)
	case *tparse.PipeNode:
		w.pipe(a, dotRoot)
	}
}
