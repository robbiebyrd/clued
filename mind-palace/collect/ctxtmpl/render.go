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

// maxOutput bounds what one render may print.
const maxOutput = 1 << 20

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
	return m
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
	bodyRoots, all, err := t.bodyRoots()
	if err != nil {
		return Result{}, err
	}
	if !all {
		used = append(used, resolveRoots(fields, bodyRoots, false)...)
	}

	root := map[string]any{}
	missing := map[string]string{} // lower-case name -> error, for sources the footer names
	for f, v := range data {
		root[f] = exposed(v)
	}
	var down []string
	for _, f := range dedupe(used) {
		v, ok := data[f]
		if !ok {
			root[f] = map[string]any{"State": string(ctxdata.Unavailable), "Error": unknownSource}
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
func exposed(v ctxdata.Value) any {
	if v == nil {
		return map[string]any{"State": string(ctxdata.Unavailable)}
	}
	if v.Info().State == ctxdata.Fresh {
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

// limitedBuffer fails a write that would take the output past maxOutput.
type limitedBuffer struct{ bytes.Buffer }

var errTooLong = errors.New("output exceeds 1 MiB")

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
