package links

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// text is what the scanner searches: one text of an event, or several, each
// on a line, without their private spans. It knows what masking hides in each,
// which depends on all of the text and not on the link alone.
type text struct {
	string
	masks *redact.Redactor // nil when nothing is masked
	parts []part
}

// part is one text of the event, which is at at in the searched one and n bytes
// long there.
type part struct {
	at, n  int
	text   redact.Text
	traced bool
	hidden []redact.Hidden
}

// textOf is the text of one string of the event, cut to maxScan. Masking reads
// all of the string.
func (s *Scanner) textOf(raw string) *text {
	b := textBuilder{masks: s.Masks}
	b.add(redact.Place{}.Text(raw))
	return b.text()
}

type textBuilder struct {
	strings.Builder
	masks *redact.Redactor
	parts []part
}

func (b *textBuilder) add(t redact.Text) {
	b.parts = append(b.parts, part{at: b.Len(), n: len(t.Public), text: t})
	b.WriteString(t.Public)
}

func (b *textBuilder) text() *text {
	return &text{string: clip(b.String()), masks: b.masks, parts: b.parts}
}

// hidden is what masking hides in t[from:to], with its places in that. The
// rules run on a part when the first link of it is found: most have none.
func (t *text) hidden(from, to int) []redact.Hidden {
	if t.masks == nil {
		return nil
	}
	var out []redact.Hidden
	for i := range t.parts {
		p := &t.parts[i]
		if from >= p.at+p.n || to <= p.at {
			continue
		}
		if !p.traced {
			p.hidden, p.traced = t.masks.Hidden(p.text), true
		}
		for _, h := range p.hidden {
			h.From, h.To = h.From+p.at-from, h.To+p.at-from
			if touches(h, 0, to-from) {
				out = append(out, h)
			}
		}
	}
	return out
}

// masked is the link that recognise finds in the address raw, made again from
// the address as masking leaves it, so that its title and key hold nothing
// hidden. There is none when masking hides what names the artifact. A hidden
// host is left out with the rest of the address: a ticket or a pull request
// still has its ID, but not its provider, which would tell the host.
func masked(raw string, hidden []redact.Hidden, recognise func(string) (Link, bool)) (Link, bool) {
	l, ok := recognise(raw)
	if !ok || len(hidden) == 0 {
		return l, ok
	}
	// The login is no part of a link, whether it is hidden or not.
	host := strings.Index(raw, "://") + len("://")
	scheme, path := raw[:host], len(raw)
	if i := strings.IndexAny(raw[host:], "/?#"); i >= 0 {
		path = host + i
	}
	host += strings.LastIndexByte(raw[host:path], '@') + 1
	start, hostHidden := scheme+raw[host:path], false
	for _, h := range hidden {
		if touches(h, 0, len(scheme)) || touches(h, host, path) {
			start, hostHidden = "https://hidden.invalid", true
		}
	}
	m, ok := recognise(start + maskedPart(raw, hidden, path, len(raw)))
	if !ok || m.Kind != l.Kind || m.ID != l.ID {
		return Link{}, false
	}
	if m.Title != l.Title {
		m.Title = "" // a mark, or a mark and some words
	}
	if hostHidden {
		m.URL, m.Provider = "", ""
	}
	return m, m.ID != "" || m.URL != ""
}

func touches(h redact.Hidden, from, to int) bool { return h.From < to && h.To > from }

// maskedPart is s[from:to] with the marks of what is hidden, also of what is
// so only in part.
func maskedPart(s string, hidden []redact.Hidden, from, to int) string {
	var b strings.Builder
	for _, h := range hidden {
		if touches(h, from, to) {
			b.WriteString(s[from:max(from, h.From)])
			b.WriteString(h.Mark)
			from = min(to, h.To)
		}
	}
	return b.String() + s[from:to]
}

// maskedAlone is the link as the store masks it, each field for itself, where
// a rule can match what it does not in the text around it (^ACME-1$). The title
// and the key then come from the masked fields too. It is all that can be done
// for a link that comes without its text (MaskStored). There is none when its
// name is hidden, now or by who sent it.
func maskedAlone(l Link, r *redact.Redactor, recognise func(string) (Link, bool)) (Link, bool) {
	if r == nil {
		return l, true
	}
	changed := func(s string) bool { m, _ := r.String(s); return m != s }
	made, known := recognise(l.URL)
	typed := l.Source == SourceUser && l.Title != made.Title // by the user, not made from the address
	if hidden := r.Hidden(redact.Place{}.Text(l.URL)); len(hidden) > 0 {
		m, ok := masked(l.URL, hidden, recognise)
		if !ok || m.ID != l.ID {
			return Link{}, false
		}
		if l.Title != made.Title {
			m.Title = l.Title
		}
		m.Source, l = l.Source, m
		made, known = recognise(l.URL)
	}
	if hasMark(l.URL) && !known || hasMark(l.ID) || changed(l.ID) {
		return Link{}, false
	}
	title, _ := r.String(l.Title)
	if !typed && (title != l.Title || hasMark(title) || hasMark(made.Title)) {
		title = ""
	}
	if l.Provider == "confluence" || hasMark(made.Title) {
		// The address does not show, or no more, what the title was made from.
		for _, dash := range []string{"-", "_", "+"} {
			if changed(strings.ReplaceAll(title, " ", dash)) {
				title = ""
			}
		}
	}
	l.Title = title
	if changed(l.Provider) {
		l.Provider = ""
	}
	return l, true
}

// hasMark reports a mark of masking in s, also one that is cut or, in a title,
// without its dashes.
func hasMark(s string) bool {
	return strings.Contains(s, "[REDACTED:") || strings.Contains(s, "[PRIVATE]")
}

// MaskStored is a value of session.LinksField or session.UserLinksField as a
// store with the masking of r keeps it, whoever made it: the title and the key
// of each link come from its masked fields, and one whose name is hidden is left
// out. It is the redact.LinkRule of the stores. What the user removed has only
// its key, which stays.
func MaskStored(r *redact.Redactor, v any) any {
	entries, ok := asDoc(v)
	if !ok {
		return v
	}
	out := session.Doc{}
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		l, state, ok := read(entries[key])
		if !ok || state == stateRemoved {
			out[key] = entries[key]
			continue
		}
		recognise := FromURL
		if l.Source == SourceUser {
			recognise = parserOf(l.Kind)
		}
		if l, ok = maskedAlone(l, r, recognise); !ok {
			continue
		}
		entry, _ := asDoc(entries[key])
		entry = maps.Clone(entry)
		for name, text := range l.texts() {
			if entry[name] = text; text == "" {
				delete(entry, name)
			}
		}
		if same, ok := out[l.Key()].(session.Doc); ok { // but for what is hidden
			maps.Copy(same, entry)
			continue
		}
		out[l.Key()] = entry
	}
	return out
}

// parserOf reads an address as Parse does for a link of the kind.
func parserOf(kind string) func(string) (Link, bool) {
	return func(s string) (Link, bool) { l, err := Parse(s, kind, ""); return l, err == nil }
}

// ParseMasked is Parse of a link that will be stored with the masking of r,
// nil for none: its key and its title come from what masking leaves. A title of
// the user's own keeps its marks.
func ParseMasked(r *redact.Redactor, ref, kind, title string) (Link, error) {
	if r == nil {
		return Parse(ref, kind, title)
	}
	l, err := Parse(ref, kind, "")
	if err != nil {
		return Link{}, err
	}
	text := redact.Place{}.Text(strings.TrimSpace(ref))
	hidden := r.Hidden(text)
	ok := len(hidden) == 0
	if webURL(text.Public) != nil {
		l, ok = masked(text.Public, hidden, parserOf(kind))
	}
	if ok {
		title, _ = r.String(title)
		if title = clean(title); title != "" {
			l.Title = title
		}
		l, ok = maskedAlone(l, r, parserOf(kind))
	}
	if !ok {
		return Link{}, errors.New("masking (redactAtCapture) hides what names the link")
	}
	return l, nil
}
