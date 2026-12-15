package ctxtmpl

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/render"
)

// maxOutput bounds what one render may print, and any one string it builds.
const maxOutput = 1 << 20

var errTooLong = errors.New("output exceeds 1 MiB")

// unknownSource is the error of a root name no source answers to: the
// template was written for a newer clued.
const unknownSource = "unknown source"

// Result is one rendered template.
type Result struct {
	Report      collect.Report // the sections, empty without any
	Text        string         // capped, footer included
	Unavailable []string       // source names
}

// markerStart and markerSep frame the text section writes into the output;
// the render's own random nonce follows markerStart, so nothing the data
// holds can pass for one.
const (
	markerStart = "\x00"
	markerSep   = "\x01"
)

// funcMap is the render package's functions plus the context formatters. All
// of them only format: none reads a file, runs a command or uses the network.
func funcMap(now func() time.Time, section func(string) string) template.FuncMap {
	m := render.Funcs()
	m["head"] = func(n int, s string) string {
		if n <= 0 {
			return ""
		}
		lines := strings.SplitAfter(s, "\n")
		if len(lines) <= n {
			return s
		}
		return strings.TrimRight(strings.Join(lines[:n], ""), "\n")
	}
	m["trunc"] = func(n int, s string) string {
		if n <= 0 {
			return ""
		}
		for i := range s {
			if n == 0 {
				return s[:i]
			}
			n--
		}
		return s
	}
	m["default"] = func(d, v any) any {
		if isEmpty(v) {
			return d
		}
		return v
	}
	m["age"] = func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return humanAge(now().Sub(t))
	}
	m["rfc3339"] = func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	m["indent"] = func(s string) string {
		lines := strings.Split(s, "\n")
		for i, l := range lines {
			if l != "" {
				lines[i] = "  " + l
			}
		}
		return strings.Join(lines, "\n")
	}
	m["section"] = section
	// The builtins that make strings are replaced so none can grow one past
	// maxOutput; a FuncMap entry takes precedence over a builtin. A result is
	// checked after the call, except where the size is known before
	// (join, heading, printf widths). Methods of data are not checked: a
	// repository template may not call one with arguments, and a trusted
	// template is the user's own.
	m["print"] = fmt.Sprint
	m["println"] = fmt.Sprintln
	m["printf"] = func(format string, args ...any) (string, error) {
		if err := checkFormat(format); err != nil {
			return "", err
		}
		return fmt.Sprintf(format, args...), nil
	}
	m["html"] = template.HTMLEscaper
	m["js"] = template.JSEscaper
	m["urlquery"] = template.URLQueryEscaper
	m["join"] = func(elems []string, sep string) (string, error) {
		n := len(sep) * len(elems)
		for _, e := range elems {
			n += len(e)
		}
		if n > maxOutput {
			return "", errTooLong
		}
		return strings.Join(elems, sep), nil
	}
	m["heading"] = func(depth int) (string, error) {
		if depth > maxWidth {
			return "", errTooLong
		}
		return "#" + strings.Repeat("#", max(depth, 1)+1), nil
	}
	for k, f := range m {
		m[k] = guard(f)
	}
	return m
}

// maxWidth bounds a printf width or precision.
const maxWidth = 1000

// checkFormat refuses a printf verb whose width or precision could make a
// huge string: a number past maxWidth, or one taken from an argument.
func checkFormat(f string) error {
	for i := 0; i < len(f); i++ {
		if f[i] != '%' {
			continue
		}
		i++
		n := 0
		for ; i < len(f) && strings.IndexByte("+-# 0123456789.*[]", f[i]) >= 0; i++ {
			switch c := f[i]; {
			case c == '*' || c == '[':
				return errors.New("printf: width or precision from an argument is not allowed")
			case c >= '0' && c <= '9':
				n = n*10 + int(c-'0')
				if n > maxWidth {
					return fmt.Errorf("printf: width or precision above %d", maxWidth)
				}
			default:
				n = 0
			}
		}
	}
	return nil
}

// guard wraps a template function so that a string it returns longer than
// maxOutput is an error (the template package turns the panic into one).
func guard(f any) any {
	fv := reflect.ValueOf(f)
	ft := fv.Type()
	if ft.Kind() != reflect.Func || ft.NumOut() == 0 || ft.Out(0).Kind() != reflect.String {
		return f
	}
	return reflect.MakeFunc(ft, func(args []reflect.Value) []reflect.Value {
		var out []reflect.Value
		if ft.IsVariadic() {
			out = fv.CallSlice(args)
		} else {
			out = fv.Call(args)
		}
		if out[0].Len() > maxOutput {
			panic(errTooLong)
		}
		return out
	}).Interface()
}

func isEmpty(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array, reflect.String:
		return rv.Len() == 0
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil()
	}
	return rv.IsZero()
}

func humanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
}

// Render fills the template. data is keyed by field ("Git"); a field the body
// reads that data lacks is a source this binary does not know. A source that
// is not fresh shows the template its Meta only. maxChars (when positive)
// overrides the template's own cap.
func (t *Template) Render(ctx context.Context, data map[string]ctxdata.Value, vars map[string]string, maxChars int) (Result, error) {
	fields := make([]string, 0, len(data))
	for f := range data {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	used, err := t.Uses(fields)
	if err != nil {
		return Result{}, err
	}
	body, err := t.bodyRoots()
	if err != nil {
		return Result{}, err
	}
	if !body.all {
		used = append(used, resolveRoots(fields, body.roots, false)...)
	}

	root := map[string]any{}
	missing := map[string]string{} // lower-case name -> error, for sources the footer names
	for f, v := range data {
		root[f] = exposed(v, t.strict())
	}
	var down []string
	for _, f := range dedupe(used) {
		v, ok := data[f]
		if !ok {
			root[f] = unknownStub(body.chains[f], body.ranges[f])
			missing[strings.ToLower(f)] = unknownSource
			continue
		}
		if v == nil || v.Info().State != ctxdata.Fresh {
			if st := stateOf(v); st != ctxdata.Disabled {
				missing[strings.ToLower(f)] = errorOf(v)
			}
		}
	}
	for name := range missing {
		down = append(down, name)
	}
	sort.Strings(down)

	allVars := map[string]string{}
	for k, v := range t.Vars {
		allVars[k] = v
	}
	for k, v := range vars {
		allVars[k] = v
	}
	if t.strict() && len(allVars) > maxListLen {
		keys := make([]string, 0, len(allVars))
		for k := range allVars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys[maxListLen:] {
			delete(allVars, k)
		}
	}
	root[varsField] = allVars

	nonce, err := newNonce()
	if err != nil {
		return Result{}, err
	}
	prefix := markerStart + nonce + markerSep
	tpl, err := t.parseBody(func(name string) string {
		return prefix + strings.NewReplacer("\x00", "", "\x01", "").Replace(name) + markerStart
	})
	if err != nil {
		return Result{}, err
	}
	out, err := execute(ctx, tpl, root)
	if err != nil {
		return Result{}, err
	}

	res := Result{Unavailable: down}
	preamble, sections := splitSections(out, prefix)
	res.Report = collect.Report{Sections: sections}

	var footer string
	if len(down) > 0 && !t.HandlesUnavailable {
		parts := make([]string, len(down))
		for i, n := range down {
			parts[i] = n
			if e := missing[n]; e != "" {
				parts[i] += " (" + e + ")"
			}
		}
		footer = "[context unavailable: " + strings.Join(parts, ", ") + "]"
	}

	limit := maxChars
	if limit <= 0 {
		limit = t.MaxChars
	}
	res.Text = assemble(preamble, res.Report, footer, limit)
	return res, nil
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func stateOf(v ctxdata.Value) ctxdata.State {
	if v == nil {
		return ctxdata.Unavailable
	}
	return v.Info().State
}

func errorOf(v ctxdata.Value) string {
	if v == nil {
		return ""
	}
	return v.Info().Error
}

// exposed is what a template sees of a source: the value when it is fresh,
// otherwise an empty value of the same type that carries the Meta only.
func exposed(v ctxdata.Value, strict bool) any {
	if v == nil {
		return map[string]any{"State": string(ctxdata.Unavailable)}
	}
	if v.Info().State == ctxdata.Fresh {
		if strict {
			return capLists(v)
		}
		return v
	}
	meta := *v.Info()
	if meta.State == "" {
		meta.State = ctxdata.Unavailable
	}
	rt := reflect.TypeOf(v)
	if rt.Kind() == reflect.Pointer && rt.Elem().Kind() == reflect.Struct {
		if empty, ok := reflect.New(rt.Elem()).Interface().(ctxdata.Value); ok {
			*empty.Info() = meta
			return empty
		}
	}
	return map[string]any{"State": string(meta.State), "Error": meta.Error}
}

// unknownStub is what a template sees of a source this binary does not know:
// unavailable, with an empty list at Items and at every chain a range
// iterates (always a list, so what a range runs over is never a map built
// from the body's own reads; a read beneath such a chain fails the render),
// and an empty string at every other field chain the body reads.
// A comparison against another type (gt .X.Count 3) still fails, as the
// type of a field of an unknown source is not known.
func unknownStub(chains, ranges [][]string) map[string]any {
	m := map[string]any{}
	for _, c := range chains {
		cur := m
		for i, k := range c {
			if i == len(c)-1 {
				if _, ok := cur[k]; !ok {
					cur[k] = ""
				}
				break
			}
			sub, ok := cur[k].(map[string]any)
			if !ok {
				sub = map[string]any{}
				cur[k] = sub
			}
			cur = sub
		}
	}
	for _, c := range ranges { // a chain a range iterates is an empty list
		cur, ok := m, len(c) > 0
		for i := 0; ok && i < len(c); i++ {
			if i == len(c)-1 {
				cur[c[i]] = []any{}
				break
			}
			cur, ok = cur[c[i]].(map[string]any)
		}
	}
	m["Items"] = []any{}
	m["State"] = string(ctxdata.Unavailable)
	m["Error"] = unknownSource
	return m
}

// maxListLen is how many entries of a list (or of the variables) a repository
// template sees (trusted templates see them all): three nested ranges then
// run at most 200^3 times.
const maxListLen = 200

// capLists returns v, or a copy of it whose lists are cut to maxListLen; the
// collected value itself (which the cache and the caller keep) is not changed.
func capLists(v ctxdata.Value) ctxdata.Value {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.Elem().Kind() != reflect.Struct || !longLists(rv.Elem()) {
		return v
	}
	cp := reflect.New(rv.Elem().Type())
	cp.Elem().Set(rv.Elem())
	cutLists(cp.Elem())
	return cp.Interface().(ctxdata.Value)
}

func longLists(s reflect.Value) bool {
	for i := 0; i < s.NumField(); i++ {
		f := s.Field(i)
		switch {
		case f.Kind() == reflect.Slice && f.Len() > maxListLen:
			return true
		case f.Kind() == reflect.Struct && longLists(f):
			return true
		}
	}
	return false
}

func cutLists(s reflect.Value) {
	for i := 0; i < s.NumField(); i++ {
		f := s.Field(i)
		switch {
		case !f.CanSet():
		case f.Kind() == reflect.Slice && f.Len() > maxListLen:
			f.Set(f.Slice(0, maxListLen))
		case f.Kind() == reflect.Struct:
			cutLists(f)
		}
	}
}

// limitedBuffer fails a write that would take the output past maxOutput.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxOutput {
		return 0, errTooLong
	}
	return b.Buffer.Write(p)
}

// execute runs the template, giving up at the context's end. The template
// language cannot be interrupted, so a loop that never prints is abandoned
// to finish on its own goroutine; its buffer is not read again.
func execute(ctx context.Context, tpl *template.Template, root map[string]any) (string, error) {
	type outcome struct {
		text string
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		var buf limitedBuffer
		var o outcome
		defer func() {
			if r := recover(); r != nil {
				o = outcome{err: fmt.Errorf("render: %v", r)}
			}
			done <- o
		}()
		if err := tpl.Execute(&buf, root); err != nil {
			o.err = fmt.Errorf("render: %w", err)
			return
		}
		o.text = buf.String()
	}()
	select {
	case o := <-done:
		return o.text, o.err
	case <-ctx.Done():
		return "", fmt.Errorf("render: %w", ctx.Err())
	}
}

func newNonce() (string, error) {
	var b [12]byte
	if _, err := randRead(b[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", b), nil
}

// splitSections cuts the output at the markers this render wrote. Text before
// the first marker is the preamble.
func splitSections(out, prefix string) (string, []collect.Section) {
	parts := strings.Split(out, prefix)
	preamble := parts[0]
	var sections []collect.Section
	for _, p := range parts[1:] {
		name, body, ok := strings.Cut(p, markerStart)
		if !ok {
			continue
		}
		sections = append(sections, collect.Section{Name: name, Body: strings.TrimPrefix(body, "\n")})
	}
	return preamble, sections
}

// assemble joins the preamble, the (capped) sections and the footer in at
// most limit bytes (when positive); the footer is kept whole.
func assemble(preamble string, rep collect.Report, footer string, limit int) string {
	reserve := 0
	if footer != "" {
		reserve = len(footer) + 1
	}
	room := -1
	if limit > 0 {
		room = limit - reserve
		if room < 0 {
			room = 0
		}
	}
	var body string
	if len(rep.Sections) > 0 {
		pre := strings.TrimLeft(preamble, "\n")
		if strings.TrimSpace(pre) == "" {
			pre = ""
		}
		r := room
		if r >= 0 {
			r -= len(pre)
			if r < 0 {
				r = 0
			}
		}
		capped := rep.Capped(r)
		if r >= 0 && len(capped) == r {
			capped = trimPartial(capped) // Capped may have cut inside a character
		}
		body = pre + capped
	} else {
		body = capText(preamble, room)
	}
	body = fitRunes(body, room)
	if footer == "" {
		return body
	}
	if body == "" {
		if limit <= 0 {
			return footer
		}
		return fitRunes(footer, limit)
	}
	return strings.TrimRight(body, "\n") + "\n" + footer
}

// capText cuts s to at most max bytes (when not negative) at a line break and
// marks the cut.
func capText(s string, max int) string {
	if max < 0 || len(s) <= max {
		return s
	}
	mark := "\n" + collect.Trimmed
	if max <= len(mark) {
		return fitRunes(s, max)
	}
	keep := fitRunes(s, max-len(mark))
	if nl := strings.LastIndexByte(keep, '\n'); nl > 0 {
		keep = keep[:nl]
	}
	return keep + mark
}

// fitRunes cuts s to at most max bytes (when not negative) without leaving a
// partial character at the end.
func fitRunes(s string, max int) string {
	if max < 0 || len(s) <= max {
		return s
	}
	return trimPartial(s[:max])
}

// trimPartial drops a partial character from the end of s.
func trimPartial(s string) string {
	for i := 0; i < utf8.UTFMax && len(s) > 0; i++ {
		if r, size := utf8.DecodeLastRuneInString(s); r == utf8.RuneError && size == 1 {
			s = s[:len(s)-1]
			continue
		}
		break
	}
	return s
}

func randRead(b []byte) (int, error) { return rand.Read(b) }
