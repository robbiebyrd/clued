package ctxtmpl

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"text/template"
	tparse "text/template/parse"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// varsField is the root field that holds the caller's variables; it is not a
// source.
const varsField = "Vars"

// parseBody parses the body with the shared functions and a stand-in for
// section, which only the renderer gives a meaning.
func (t *Template) parseBody(section func(string) string) (*template.Template, error) {
	return template.New(t.Name).Funcs(funcMap(t.now, section, t.bounded())).Option("missingkey=zero").Parse(t.Body)
}

// bounded reports whether a render of the template is held to maxOutput and
// maxBuilt. A built-in template is not: it ships with clued, prints only
// what its sources collected, and its callers cap the text (the prime report
// is cut with Report.Capped), so a large key document or plan must not cost
// the whole report.
func (t *Template) bounded() bool { return t.Layer != LayerBuiltIn }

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
	ranges map[string][][]string // root name -> chains a range iterates
}

// maxRangeDepth bounds how deep ranges may nest in a repository template.
const maxRangeDepth = 3

// strict reports whether the template comes from a layer that is not the
// user's own: a repository template is whatever a checkout holds, so it may
// not define or call templates, assign variables, or range over anything the
// walk cannot type as a list or map of data.
func (t *Template) strict() bool { return t.Layer != LayerUser && t.Layer != LayerBuiltIn }

// rootTypes is the type of each data field; a root name not here is a
// source this binary does not know.
var rootTypes = map[string]reflect.Type{
	"Env": reflect.TypeFor[ctxdata.Env](), "Clued": reflect.TypeFor[ctxdata.Clued](),
	"Files": reflect.TypeFor[ctxdata.Files](), "Git": reflect.TypeFor[ctxdata.Git](),
	"Worktree": reflect.TypeFor[ctxdata.Worktree](), "PR": reflect.TypeFor[ctxdata.PR](),
	"Stories": reflect.TypeFor[ctxdata.Stories](), "Plans": reflect.TypeFor[ctxdata.Plans](),
	"Session": reflect.TypeFor[ctxdata.Session](), "Memory": reflect.TypeFor[ctxdata.Memory](),
	"Build": reflect.TypeFor[ctxdata.Build](), "Changes": reflect.TypeFor[ctxdata.Changes](),
	"Touches": reflect.TypeFor[ctxdata.Touches](),
	"Verify":  reflect.TypeFor[ctxdata.Verify](),
	"Budget":  reflect.TypeFor[ctxdata.Budget](),
	"Peers":   reflect.TypeFor[ctxdata.Peers](),
	"Impact":  reflect.TypeFor[ctxdata.Impact](),
	"Links":   reflect.TypeFor[ctxdata.Links](),
	"Cloud":   reflect.TypeFor[ctxdata.Cloud](),
	varsField: reflect.TypeFor[map[string]string](),
}

// bodyRoots walks the parse tree for the root fields it reads and, for a
// repository template, refuses what could run away.
func (t *Template) bodyRoots() (usage, error) {
	tpl, err := t.parseBody(func(string) string { return "" })
	if err != nil {
		return usage{}, err
	}
	w := &walker{
		strict: t.strict(), seen: map[string]bool{},
		chains: map[string][][]string{}, ranges: map[string][][]string{},
		vars: map[string]val{},
	}
	if w.strict && len(tpl.Templates()) > 1 {
		w.fail("define and block are not allowed")
	}
	for _, tt := range tpl.Templates() {
		if tt.Tree == nil || tt.Tree.Root == nil {
			continue
		}
		dot := val{}
		if tt.Name() == tpl.Name() {
			dot = rootVal
		}
		w.root = dot
		w.list(tt.Tree.Root, dot, 0)
	}
	if w.err != "" {
		return usage{}, fmt.Errorf("template %q: %s", t.Name, w.err)
	}
	return usage{roots: w.roots, all: w.all, chains: w.chains, ranges: w.ranges}, nil
}

// val is what the walk knows of a value: its static type, and the chain of
// fields from the root that leads to it when there is one.
type val struct {
	kind   kind
	typ    reflect.Type // for kTyped
	prefix []string     // chain from the root; nil when not rooted
	rooted bool
}

type kind int

const (
	kNone  kind = iota // unknown
	kRoot              // the data root
	kTyped             // a value of typ
	kStub              // a field of a source this binary does not know
)

var rootVal = val{kind: kRoot, rooted: true}

type walker struct {
	strict bool
	roots  []string
	seen   map[string]bool
	chains map[string][][]string
	ranges map[string][][]string
	all    bool
	err    string
	root   val // what "$" is
	vars   map[string]val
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

// field follows idents from base.
func (w *walker) field(base val, idents []string) val {
	if len(idents) == 0 {
		return base
	}
	switch base.kind {
	case kRoot:
		name := idents[0]
		var v val
		if name == varsField {
			v = val{kind: kTyped, typ: rootTypes[varsField]}
		} else if rt, ok := rootTypes[name]; ok {
			v = val{kind: kTyped, typ: rt, rooted: true, prefix: []string{name}}
		} else {
			v = val{kind: kStub, rooted: true, prefix: []string{name}}
		}
		if name != varsField {
			w.chain(idents)
		}
		for _, id := range idents[1:] {
			v = step(v, id)
		}
		if v.rooted {
			v.prefix = append([]string{name}, idents[1:]...)
		}
		return v
	case kTyped, kStub:
		if base.rooted {
			w.chain(append(append([]string(nil), base.prefix...), idents...))
		}
		v := base
		for _, id := range idents {
			v = step(v, id)
		}
		if base.rooted {
			v.rooted, v.prefix = true, append(append([]string(nil), base.prefix...), idents...)
		} else {
			v.rooted, v.prefix = false, nil
		}
		return v
	}
	return val{}
}

// step follows one field name from a typed value.
func step(v val, name string) val {
	if v.kind != kTyped {
		return v
	}
	t := v.typ
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		if f, ok := t.FieldByName(name); ok && f.IsExported() {
			return val{kind: kTyped, typ: f.Type}
		}
	case reflect.Map:
		if t.Key().Kind() == reflect.String {
			return val{kind: kTyped, typ: t.Elem()}
		}
	}
	return val{}
}

// element returns the value a range over v yields and whether v is a list or
// map of data.
func element(v val) (val, bool) {
	switch v.kind {
	case kStub:
		return val{kind: kStub, rooted: v.rooted, prefix: v.prefix}, true
	case kTyped:
		t := v.typ
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		switch t.Kind() {
		case reflect.Slice, reflect.Array, reflect.Map:
			return val{kind: kTyped, typ: t.Elem(), rooted: v.rooted, prefix: v.prefix}, true
		}
	}
	return val{}, false
}

func (w *walker) list(l *tparse.ListNode, dot val, depth int) {
	if l == nil {
		return
	}
	for _, n := range l.Nodes {
		w.node(n, dot, depth)
	}
}

// scoped runs f with a copy of the variables, so what it declares goes out
// of scope with it.
func (w *walker) scoped(f func()) {
	saved := w.vars
	w.vars = make(map[string]val, len(saved))
	for k, v := range saved {
		w.vars[k] = v
	}
	f()
	w.vars = saved
}

func (w *walker) node(n tparse.Node, dot val, depth int) {
	switch n := n.(type) {
	case *tparse.ActionNode:
		w.pipe(n.Pipe, dot, true)
	case *tparse.IfNode:
		w.scoped(func() {
			w.pipe(n.Pipe, dot, true)
			w.list(n.List, dot, depth)
		})
		w.list(n.ElseList, dot, depth)
	case *tparse.WithNode:
		w.scoped(func() {
			v := w.pipe(n.Pipe, dot, true)
			w.list(n.List, v, depth)
		})
		w.list(n.ElseList, dot, depth)
	case *tparse.RangeNode:
		w.scoped(func() {
			v := w.pipe(n.Pipe, dot, false)
			elem, ok := element(v)
			if w.strict {
				if !ok {
					w.fail("range is allowed only over a list or map of data")
				}
				// A source itself is never a list (a known one is a struct),
				// and an unknown one's stub is a map with a key per field
				// the body reads.
				if v.kind == kStub && len(v.prefix) < 2 {
					w.fail("range over a whole source is not allowed")
				}
				if depth+1 > maxRangeDepth {
					w.fail(fmt.Sprintf("ranges nest deeper than %d", maxRangeDepth))
				}
			}
			if v.kind == kStub && v.rooted {
				w.ranges[v.prefix[0]] = append(w.ranges[v.prefix[0]], v.prefix[1:])
			}
			decl := n.Pipe.Decl
			switch len(decl) {
			case 1:
				w.vars[decl[0].Ident[0]] = elem
			case 2:
				w.vars[decl[0].Ident[0]] = val{kind: kTyped, typ: reflect.TypeFor[int]()}
				w.vars[decl[1].Ident[0]] = elem
			}
			w.list(n.List, elem, depth+1)
		})
		w.list(n.ElseList, dot, depth)
	case *tparse.TemplateNode:
		if w.strict {
			w.fail("template calls are not allowed")
		}
		w.pipe(n.Pipe, dot, true)
	case *tparse.ListNode:
		w.list(n, dot, depth)
	}
}

// pipe evaluates a pipeline: the type of its value when it is one field
// chain or variable, else unknown. declare says whether its variable
// declarations take effect (a range's are made by the range).
func (w *walker) pipe(p *tparse.PipeNode, dot val, declare bool) val {
	if p == nil {
		return val{}
	}
	var out val
	single := len(p.Cmds) == 1 && len(p.Cmds[0].Args) == 1
	for ci, c := range p.Cmds {
		if w.strict && len(c.Args) > 0 && (len(c.Args) > 1 || ci > 0) {
			// A field, chain or variable path that takes arguments is a method
			// of the data being called; nesting such calls (a time's Format)
			// grows a string without any check.
			switch f := c.Args[0].(type) {
			case *tparse.FieldNode, *tparse.ChainNode:
				w.fail("methods of data may not be called with arguments")
			case *tparse.VariableNode:
				if len(f.Ident) > 1 {
					w.fail("methods of data may not be called with arguments")
				}
			}
		}
		for _, a := range c.Args {
			v := w.arg(a, dot)
			if single {
				out = v
			}
		}
	}
	if w.strict && p.IsAssign {
		w.fail("assignment is not allowed")
	}
	if declare {
		for _, d := range p.Decl {
			w.vars[d.Ident[0]] = out
		}
	}
	return out
}

func (w *walker) arg(a tparse.Node, dot val) val {
	switch a := a.(type) {
	case *tparse.FieldNode:
		return w.field(dot, a.Ident)
	case *tparse.VariableNode:
		if a.Ident[0] == "$" {
			if len(a.Ident) == 1 {
				w.all = true
			}
			return w.field(w.root, a.Ident[1:])
		}
		return w.field(w.vars[a.Ident[0]], a.Ident[1:])
	case *tparse.DotNode:
		if dot.kind == kRoot {
			w.all = true
		}
		return dot
	case *tparse.ChainNode:
		return w.field(w.arg(a.Node, dot), a.Field)
	case *tparse.PipeNode:
		return w.pipe(a, dot, true)
	}
	return val{}
}
