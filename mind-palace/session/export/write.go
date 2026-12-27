package export

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/render"
)

// exporter writes one account's sessions. It reads the lists of a session part
// by part and holds no list whole.
type exporter struct {
	store     session.Store
	accountID string
	r         *redact.Redactor // nil for a raw export
	usage     func(ctx context.Context, id string) *render.Usage
	dir       string // for temporary files
	// withoutOriginal counts the lines of another agent than Claude Code that
	// were written as decoded, for want of their original text.
	withoutOriginal int
}

// transcript is what an export keeps of a session's lines while it reads them:
// a part can replace lines that came before it (session.Store.EachPart).
type transcript struct {
	json, rows *spool // as in session.json, and as in the JSONL; nil when not wanted
	doc        *render.Builder
	decoded    []bool // the lines without the original text they should have
}

func (t *transcript) drop() {
	t.json.drop()
	t.rows.drop()
}

// document is the session as md and html show it. They hold no line as it was
// written, so the originals are not read.
func (e *exporter) document(ctx context.Context, id string) (render.Model, error) {
	s, err := e.session(ctx, id)
	if err != nil {
		return render.Model{}, err
	}
	t := &transcript{doc: &render.Builder{}}
	if err := e.transcript(ctx, id, t); err != nil {
		return render.Model{}, err
	}
	return t.doc.Model(s, e.usage(ctx, id)), nil
}

// jsonl writes the transcript as the agent did, one stored line per row, by
// seq: the original text of a line that has one, else the decoded line, HTML
// not escaped, as restore writes it. The lines of a session with several
// rollouts follow each other in one file.
func (e *exporter) jsonl(ctx context.Context, w io.Writer, id string) error {
	if _, err := e.session(ctx, id); err != nil {
		return err
	}
	rows, err := newSpool(e.dir)
	if err != nil {
		return err
	}
	t := &transcript{rows: rows}
	defer t.drop()
	if err := e.transcript(ctx, id, t); err != nil {
		return err
	}
	e.count(t)
	return rows.copyTo(w)
}

// zip writes <id>/session.json (what import reads), <id>/<id>.jsonl and
// <id>/<id>.md of each session. A session that import would not read back is an
// error.
func (e *exporter) zip(ctx context.Context, w io.Writer, ids []string) error {
	zw := zip.NewWriter(w)
	for _, id := range ids {
		if !filepath.IsLocal(id) || strings.ContainsAny(id, `/\`) {
			return fmt.Errorf("session id %q is not a single path element", id)
		}
		if err := e.zipSession(ctx, zw, id); err != nil {
			return err
		}
	}
	return zw.Close()
}

func (e *exporter) zipSession(ctx context.Context, zw *zip.Writer, id string) error {
	create := func(name string) (io.Writer, error) {
		return zw.CreateHeader(&zip.FileHeader{Name: id + "/" + name, Method: zip.Deflate, Modified: time.Now()})
	}
	s, err := e.session(ctx, id)
	if err != nil {
		return err
	}
	t := &transcript{doc: &render.Builder{}}
	defer t.drop()
	if t.json, err = newSpool(e.dir); err != nil {
		return err
	}
	if t.rows, err = newSpool(e.dir); err != nil {
		return err
	}
	f, err := create("session.json")
	if err != nil {
		return err
	}
	if err := e.bundle(ctx, f, id, s, t); err != nil {
		return err
	}
	e.count(t)
	if f, err = create(id + ".jsonl"); err != nil {
		return err
	}
	if err := t.rows.copyTo(f); err != nil {
		return err
	}
	if f, err = create(id + ".md"); err != nil {
		return err
	}
	_, err = f.Write(render.Markdown(t.doc.Model(s, e.usage(ctx, id))))
	return err
}

// bundle writes session.json, a Bundle: its fields by name, as a map has them
// in JSON. The transcript is the last of them, so what comes before it goes out
// as it is read.
func (e *exporter) bundle(ctx context.Context, to io.Writer, id string, s session.Doc, t *transcript) error {
	w := &limited{w: to, left: maxBundle, id: id}
	if err := write(w, `{`); err != nil {
		return err
	}
	if err := e.list(ctx, w, id, session.ListBlobs); err != nil {
		return err
	}
	if err := write(w, ",\n  \"format\": \""+Format+"\","); err != nil {
		return err
	}
	if err := e.list(ctx, w, id, session.ListHookEvents); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(session.JSONTimes(s), "  ", "  ")
	if err != nil {
		return err
	}
	if err := write(w, ",\n  \"session\": "+string(raw)+","); err != nil {
		return err
	}
	if err := e.list(ctx, w, id, session.ListSubagents); err != nil {
		return err
	}
	if err := e.transcript(ctx, id, t); err != nil {
		return err
	}
	if err := openList(w, ",", session.ListTranscript); err != nil {
		return err
	}
	if err := t.json.copyTo(w); err != nil {
		return err
	}
	if err := closeList(w, len(t.json.ends)); err != nil {
		return err
	}
	return write(w, "\n}")
}

// list writes one list of session.json but the transcript.
func (e *exporter) list(ctx context.Context, w io.Writer, id, list string) error {
	if err := openList(w, "", list); err != nil {
		return err
	}
	n := 0
	err := e.store.EachPart(ctx, e.accountID, id, list, func(at int, docs []session.Doc) error {
		if at != n {
			return fmt.Errorf("session %s: %s goes back to %d of %d", id, list, at, n)
		}
		if list == session.ListSubagents {
			if err := addOriginals(ctx, e.store, e.accountID, id, docs); err != nil {
				return err
			}
		}
		for _, d := range docs {
			switch {
			case list == session.ListSubagents:
				d = e.line(d)
				if lacksOriginal(d) {
					e.withoutOriginal++
				}
			case list == session.ListBlobs && isBase64(d): // no text to mask
			default:
				d = e.mask(d)
			}
			raw, err := element(n, d)
			if err != nil {
				return err
			}
			if _, err := w.Write(raw); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil {
		return err
	}
	return closeList(w, n)
}

func isBase64(blob session.Doc) bool {
	encoding, _ := blob.String("encoding")
	return encoding == "base64"
}

// transcript reads the session's lines into t.
func (e *exporter) transcript(ctx context.Context, id string, t *transcript) error {
	err := e.store.EachPart(ctx, e.accountID, id, session.ListTranscript, func(at int, docs []session.Doc) error {
		if err := t.truncate(at); err != nil {
			return err
		}
		if t.rows != nil { // else no line is written as it was
			if err := addOriginals(ctx, e.store, e.accountID, id, docs); err != nil {
				return err
			}
		}
		for _, d := range docs {
			if err := t.add(e.line(d)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// A session that was forgotten meanwhile has lost lines on the way.
	if _, err := e.store.GetSession(ctx, e.accountID, id); err != nil {
		return fmt.Errorf("session %s: %w", id, err)
	}
	return nil
}

func (t *transcript) truncate(n int) error {
	if n == len(t.decoded) {
		return nil
	}
	t.decoded = t.decoded[:n]
	if t.doc != nil {
		t.doc.Truncate(n)
	}
	for _, s := range []*spool{t.json, t.rows} {
		if s != nil {
			if err := s.truncate(n); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *transcript) add(l session.Doc) error {
	if t.doc != nil {
		t.doc.Add(l)
	}
	if t.rows != nil {
		row, err := rowOf(l)
		if err != nil {
			return err
		}
		if err := t.rows.add(row); err != nil {
			return err
		}
	}
	if t.json != nil {
		raw, err := element(len(t.json.ends), l)
		if err != nil {
			return err
		}
		if err := t.json.add(raw); err != nil {
			return err
		}
	}
	t.decoded = append(t.decoded, lacksOriginal(l))
	return nil
}

// rowOf is a line as the JSONL has it.
func rowOf(l session.Doc) ([]byte, error) {
	if original, _ := l.String("original"); original != "" {
		return []byte(original + "\n"), nil
	}
	var row bytes.Buffer
	enc := json.NewEncoder(&row)
	enc.SetEscapeHTML(false)
	err := enc.Encode(l["line"])
	return row.Bytes(), err
}

func (e *exporter) count(t *transcript) {
	for _, decoded := range t.decoded {
		if decoded {
			e.withoutOriginal++
		}
	}
}

// session is the session's record, masked.
func (e *exporter) session(ctx context.Context, id string) (session.Doc, error) {
	s, err := e.store.GetSession(ctx, e.accountID, id)
	if err != nil {
		return nil, fmt.Errorf("session %s: %w", id, err)
	}
	return e.mask(s), nil
}

// mask masks every string of a document.
func (e *exporter) mask(d session.Doc) session.Doc {
	if e.r == nil {
		return d
	}
	masked, _ := e.r.Value(d)
	return masked.(session.Doc)
}

func (e *exporter) line(l session.Doc) session.Doc {
	if e.r == nil {
		return l
	}
	return maskLine(e.r, l)
}

// element is a document as the n-th of a list in session.json.
func element(n int, d session.Doc) ([]byte, error) {
	const indent = "\n    "
	raw, err := json.MarshalIndent(session.JSONTimes(d), indent[1:], "  ")
	if err != nil {
		return nil, err
	}
	before := indent
	if n > 0 {
		before = "," + indent
	}
	return append([]byte(before), raw...), nil
}

func openList(w io.Writer, before, name string) error {
	return write(w, before+"\n  \""+name+"\": [")
}

func closeList(w io.Writer, n int) error {
	if n == 0 {
		return write(w, "]")
	}
	return write(w, "\n  ]")
}

func write(w io.Writer, s string) error {
	_, err := io.WriteString(w, s)
	return err
}

// limited refuses a session.json that import would not read (maxBundle).
type limited struct {
	w    io.Writer
	left uint64
	id   string
}

func (l *limited) Write(p []byte) (int, error) {
	if uint64(len(p)) > l.left {
		return 0, fmt.Errorf("session %s: session.json is too large: session import reads at most %d bytes", l.id, maxBundle)
	}
	l.left -= uint64(len(p))
	return l.w.Write(p)
}
