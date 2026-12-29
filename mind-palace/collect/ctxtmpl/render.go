package ctxtmpl

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/render"
)

// maxOutput bounds what one render of a user or repository template may
// print, and any one string it builds.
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
// bounded applies maxOutput and maxBuilt to the strings they return.
func funcMap(now func() time.Time, section func(string) string, bounded bool) template.FuncMap {
	m := render.Funcs()
	// head and lineCount read the line breaks that end s as the end of the
	// text, not as empty lines: head returns the first n lines without the
	// line break after the last of them.
	m["head"] = func(n int, s string) string {
		if n <= 0 {
			return ""
		}
		s = strings.TrimRight(s, "\n")
		lines := strings.SplitAfter(s, "\n")
		if len(lines) <= n {
			return s
		}
		return strings.TrimSuffix(strings.Join(lines[:n], ""), "\n")
	}
	m["lineCount"] = func(s string) int {
		s = strings.TrimRight(s, "\n")
		if s == "" {
			return 0
		}
		return strings.Count(s, "\n") + 1
	}
	m["sub"] = func(a, b int) int { return a - b }
	m["sessionBody"] = sessionBody
	m["memoryBody"] = MemoryBody
	m["linkLine"] = LinkLine
	m["docLine"] = DocLine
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
	// clock is a time as a person reads it in a report: the time of day in
	// the render's time zone, with the date when it is not the render's
	// day. Templates cannot read the render's clock, so they cannot tell
	// "today" themselves.
	m["clock"] = func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		n := now()
		t = t.In(n.Location())
		if y, m, d := t.Date(); y == n.Year() && m == n.Month() && d == n.Day() {
			return t.Format("15:04")
		}
		return t.Format("Jan 2 15:04")
	}
	// date is the day of a time in the render's time zone, "Jan 2".
	m["date"] = func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.In(now().Location()).Format("Jan 2")
	}
	m["human"] = humanCount
	m["rfc3339"] = func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	m["indent"] = func(s string) (string, error) {
		n := len(s)
		for l := range strings.SplitSeq(s, "\n") {
			if l != "" {
				n += 2
			}
		}
		if n > maxOutput {
			return "", errTooLong
		}
		lines := strings.Split(s, "\n")
		for i, l := range lines {
			if l != "" {
				lines[i] = "  " + l
			}
		}
		return strings.Join(lines, "\n"), nil
	}
	m["section"] = section
	// The builtins that make strings are replaced so none can grow one past
	// maxOutput; a FuncMap entry takes precedence over a builtin. The
	// variadic ones (print, println, printf, html, js, and the text urlquery
	// escapes) are built piece by piece and stop at the first piece that
	// would pass maxOutput, so no call allocates much more than that whatever
	// it is given; join, heading and indent know their size before they
	// build. Any other result (urlquery's included) is checked after the
	// call: none is longer than three times its input. A render's functions
	// may return maxBuilt bytes in all. Methods of data are not checked: a
	// repository template may not call one with arguments, and a trusted
	// template is the user's own.
	m["print"] = sprint
	m["println"] = sprintln
	m["printf"] = sprintf
	m["html"] = func(args ...any) (string, error) {
		return escape(template.HTMLEscape, args)
	}
	m["js"] = func(args ...any) (string, error) {
		return escape(template.JSEscape, args)
	}
	m["urlquery"] = func(args ...any) (string, error) {
		s, err := evalArgs(args)
		if err != nil {
			return "", err
		}
		return url.QueryEscape(s), nil
	}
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
	if !bounded {
		return m
	}
	built := 0 // bytes of the strings the functions returned in this render
	for k, f := range m {
		m[k] = guard(f, &built)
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

// maxBuilt bounds the bytes of strings one render's functions return in all:
// a variable keeps the string it holds until its scope ends, so strings under
// maxOutput each could otherwise add up without bound.
const maxBuilt = 16 * maxOutput

var errBuiltTooMuch = errors.New("template functions built more than 16 MiB")

// guard wraps a template function so that a string it returns longer than
// maxOutput, or one that takes the strings returned so far (counted in
// built) past maxBuilt, is an error (the template package turns the panic
// into one).
func guard(f any, built *int) any {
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
		n := out[0].Len()
		if n > maxOutput {
			panic(errTooLong)
		}
		*built += n
		if *built > maxBuilt {
			panic(errBuiltTooMuch)
		}
		return out
	}).Interface()
}

// sprint is fmt.Sprint built one operand at a time: a space between operands
// when neither is a string.
func sprint(args ...any) (string, error) {
	var b limitedBuffer
	prevString := false
	for i, a := range args {
		isString := a != nil && reflect.TypeOf(a).Kind() == reflect.String
		if i > 0 && !isString && !prevString {
			b.WriteString(" ")
		}
		b.WriteString(operand(a))
		prevString = isString
		if b.full {
			return "", errTooLong
		}
	}
	return b.String(), nil
}

// sprintln is fmt.Sprintln built one operand at a time.
func sprintln(args ...any) (string, error) {
	var b limitedBuffer
	for i, a := range args {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(operand(a))
		if b.full {
			return "", errTooLong
		}
	}
	b.WriteString("\n")
	if b.full {
		return "", errTooLong
	}
	return b.String(), nil
}

// operand is one operand as fmt.Sprint prints it (%v).
func operand(a any) string {
	if s, ok := a.(string); ok {
		return s
	}
	return fmt.Sprint(a)
}

// sprintf is fmt.Sprintf built one verb at a time. checkFormat has refused
// explicit argument indexes and widths or precisions taken from an argument,
// so each verb takes at most one operand, in order, and fmt formats each
// verb the same alone as in the whole format.
func sprintf(format string, args ...any) (string, error) {
	if err := checkFormat(format); err != nil {
		return "", err
	}
	var b limitedBuffer
	next := 0
	for i := 0; i < len(format) && !b.full; {
		pct := strings.IndexByte(format[i:], '%')
		if pct < 0 {
			b.WriteString(format[i:])
			break
		}
		b.WriteString(format[i : i+pct])
		i += pct
		end, verb := verbEnd(format, i)
		var operands []any // none for %%, a missing verb or a missing operand
		if verb != 0 && verb != '%' && next < len(args) {
			operands = args[next : next+1]
			next++
		}
		b.WriteString(fmt.Sprintf(format[i:end], operands...))
		i = end
	}
	if next < len(args) && !b.full {
		b.WriteString("%!(EXTRA ")
		for j, a := range args[next:] {
			if j > 0 {
				b.WriteString(", ")
			}
			if a == nil {
				b.WriteString("<nil>")
			} else {
				b.WriteString(reflect.TypeOf(a).String() + "=")
				b.WriteString(operand(a))
			}
			if b.full {
				break
			}
		}
		b.WriteString(")")
	}
	if b.full {
		return "", errTooLong
	}
	return b.String(), nil
}

// verbEnd returns where the verb that starts with the % at format[i] ends,
// and the verb (0 when the format ends first), parsed as fmt parses it:
// flags, width, a precision when the dot is not the last byte, the verb.
func verbEnd(format string, i int) (int, rune) {
	i++
	for i < len(format) && strings.IndexByte("#0+- ", format[i]) >= 0 {
		i++
	}
	for i < len(format) && format[i] >= '0' && format[i] <= '9' {
		i++
	}
	if i+1 < len(format) && format[i] == '.' {
		i++
		for i < len(format) && format[i] >= '0' && format[i] <= '9' {
			i++
		}
	}
	if i >= len(format) {
		return len(format), 0
	}
	verb, size := utf8.DecodeRuneInString(format[i:])
	return i + size, verb
}

// evalArgs is the text of a function's operands as the template package's
// html, js and urlquery see it: one string as it is, else fmt.Sprint with
// pointers followed (see printable), built within maxOutput.
func evalArgs(args []any) (string, error) {
	if len(args) == 1 {
		if s, ok := args[0].(string); ok {
			return s, nil
		}
	}
	ops := make([]any, len(args))
	for i, a := range args {
		ops[i] = a
		if p, ok := printable(reflect.ValueOf(a)); ok {
			ops[i] = p
		}
	}
	return sprint(ops...)
}

// printable is text/template's printableValue: a pointer is followed, no
// value prints as "<no value>", and a value whose pointer is an error or a
// Stringer is passed by pointer.
func printable(v reflect.Value) (any, bool) {
	if v.Kind() == reflect.Pointer {
		for ; v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface; v = v.Elem() {
			if v.IsNil() {
				break
			}
		}
	}
	if !v.IsValid() {
		return "<no value>", true
	}
	errorType := reflect.TypeFor[error]()
	stringerType := reflect.TypeFor[fmt.Stringer]()
	if !v.Type().Implements(errorType) && !v.Type().Implements(stringerType) {
		if v.CanAddr() && (reflect.PointerTo(v.Type()).Implements(errorType) || reflect.PointerTo(v.Type()).Implements(stringerType)) {
			v = v.Addr()
		} else {
			switch v.Kind() {
			case reflect.Chan, reflect.Func:
				return nil, false
			}
		}
	}
	return v.Interface(), true
}

// escape runs an escaper of the template package over the operands' text
// into a buffer that holds at most maxOutput.
func escape(esc func(io.Writer, []byte), args []any) (string, error) {
	s, err := evalArgs(args)
	if err != nil {
		return "", err
	}
	var b limitedBuffer
	esc(&b, []byte(s))
	if b.full {
		return "", errTooLong
	}
	return b.String(), nil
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

// humanCount is a count as a person reads it: 950, 200k, 1M, 1.5M, with at
// most one decimal and none when it is .0. Any integer type is accepted.
func humanCount(n any) (string, error) {
	var v int64
	switch x := n.(type) {
	case int:
		v = int64(x)
	case int32:
		v = int64(x)
	case int64:
		v = x
	default:
		return "", fmt.Errorf("human: %T is not an integer", n)
	}
	unit := func(div float64, suffix string) string {
		s := strconv.FormatFloat(float64(v)/div, 'f', 1, 64)
		return strings.TrimSuffix(s, ".0") + suffix
	}
	switch a := max(v, -v); {
	case a >= 1_000_000_000:
		return unit(1e9, "B"), nil
	case a >= 1_000_000:
		return unit(1e6, "M"), nil
	case a >= 1_000:
		return unit(1e3, "k"), nil
	}
	return strconv.FormatInt(v, 10), nil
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
	out, err := execute(ctx, tpl, root, t.bounded())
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

// limitedBuffer holds at most maxOutput bytes: a write that would pass that
// fails and marks the buffer full, and every write after it fails too. An
// unbounded one holds any amount.
type limitedBuffer struct {
	strings.Builder
	full      bool
	unbounded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.unbounded {
		return b.Builder.Write(p)
	}
	if b.full || b.Len()+len(p) > maxOutput {
		b.full = true
		return 0, errTooLong
	}
	return b.Builder.Write(p)
}

func (b *limitedBuffer) WriteString(s string) (int, error) {
	if b.unbounded {
		return b.Builder.WriteString(s)
	}
	if b.full || b.Len()+len(s) > maxOutput {
		b.full = true
		return 0, errTooLong
	}
	return b.Builder.WriteString(s)
}

// execute runs the template, giving up at the context's end. The template
// language cannot be interrupted, so a loop that never prints is abandoned
// to finish on its own goroutine; its buffer is not read again.
func execute(ctx context.Context, tpl *template.Template, root map[string]any, bounded bool) (string, error) {
	type outcome struct {
		text string
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		buf := limitedBuffer{unbounded: !bounded}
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
