package export

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// bundle is a Bundle to import, whose lists need not be in memory.
type bundle struct {
	session session.Doc
	// badSeq is the first number of a line that import does not take.
	badSeq *any
	// each gives the documents of the lists one by one, in the order of the file,
	// with about their size in bytes. Each call reads them again.
	each func(fn func(list string, d session.Doc, size int) error, lists ...string) error
}

func (b bundle) id() string {
	id, _ := b.session.String("session_id")
	return id
}

// inParts is a Bundle that is in memory.
func (b Bundle) inParts() bundle {
	lists := map[string][]session.Doc{
		session.ListTranscript: b.TranscriptLines, session.ListSubagents: b.SubagentLines, session.ListBlobs: b.Blobs, session.ListHookEvents: b.HookEvents}
	return bundle{session: b.Session, each: func(fn func(list string, d session.Doc, size int) error, names ...string) error {
		for _, name := range names {
			for _, d := range lists[name] {
				if err := fn(name, d, 0); err != nil {
					return err
				}
			}
		}
		return nil
	}}
}

// scanBundle reads one session.json to its end without keeping its lists, so
// that nothing is stored of a damaged one. The bundle reads the file again for
// each call of each, up to the end of the last list it was asked for. Its size is
// checked in the header: the zip reader ends with an error at content that is
// longer than that.
func scanBundle(f *zip.File) (bundle, error) {
	if err := checkSize(f.UncompressedSize64); err != nil {
		return bundle{}, err
	}
	var b bundle
	b.each = func(fn func(list string, d session.Doc, size int) error, lists ...string) error {
		left := slices.Clone(lists)
		_, _, err := readBundle(f, func(dec *json.Decoder, name string) (done bool, err error) {
			if !slices.Contains(lists, name) {
				return false, readList(dec, func(struct{}, int) error { return nil })
			}
			left = slices.DeleteFunc(left, func(list string) bool { return list == name })
			return len(left) == 0, readList(dec, func(d session.Doc, size int) error { return fn(name, d, size) })
		})
		return err
	}
	format, s, err := readBundle(f, func(dec *json.Decoder, list string) (done bool, err error) {
		return false, readList(dec, func(l struct{ Seq any }, _ int) error {
			if isLines(list) && b.badSeq == nil && !validSeq(l.Seq) {
				b.badSeq = &l.Seq
			}
			return nil
		})
	})
	if err != nil {
		return bundle{}, err
	}
	if format != Format {
		return bundle{}, fmt.Errorf("format %q is not %s", format, Format)
	}
	b.session = s
	return b, nil
}

func isLines(list string) bool {
	return list == session.ListTranscript || list == session.ListSubagents
}

// readBundle reads one session.json. list reads each of its lists, in the order
// of the file, and says when the rest of the file is not needed.
func readBundle(f *zip.File, list func(dec *json.Decoder, name string) (done bool, err error)) (format string, s session.Doc, err error) {
	rc, err := f.Open()
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()
	dec := json.NewDecoder(rc)
	if err := delim(dec, '{'); err != nil {
		return "", nil, err
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return "", nil, err
		}
		switch name {
		case "format":
			err = dec.Decode(&format)
		case "session":
			err = dec.Decode(&s)
		case session.ListTranscript, session.ListSubagents, session.ListBlobs, session.ListHookEvents:
			var done bool
			if done, err = list(dec, name.(string)); done && err == nil {
				return format, s, nil
			}
		default:
			err = dec.Decode(new(json.RawMessage))
		}
		if err != nil {
			return "", nil, err
		}
	}
	return format, s, delim(dec, '}')
}

// readList reads a list; null is an empty one.
func readList[T any](dec *json.Decoder, fn func(d T, size int) error) error {
	t, err := dec.Token()
	if err != nil || t == nil {
		return err
	}
	if t != json.Delim('[') {
		return fmt.Errorf("%v where a list was expected", t)
	}
	for dec.More() {
		var d T
		before := dec.InputOffset()
		if err := dec.Decode(&d); err != nil {
			return err
		}
		if err := fn(d, int(dec.InputOffset()-before)); err != nil {
			return err
		}
	}
	return delim(dec, ']')
}

func delim(dec *json.Decoder, want json.Delim) error {
	t, err := dec.Token()
	if err == nil && t != want {
		err = fmt.Errorf("%v where %v was expected", t, want)
	}
	return err
}

// importer writes the documents of one session. Transcript lines go in
// batches, everything else goes alone.
type importer struct {
	store              session.Store
	accountID, id, cwd string
	events             bool // whether hook events are stored
	n                  Imported

	lines []session.TranscriptLine
	size  int // of lines, in about bytes
}

func (im *importer) add(ctx context.Context, list string, d session.Doc, size int) error {
	switch list {
	case session.ListTranscript:
		agent, cwd := agentOf(d, im.cwd)
		original, _ := d.String("original")
		im.lines = append(im.lines, session.TranscriptLine{SessionID: im.id, Seq: intOf(d["seq"]), Line: d["line"], AccountID: im.accountID, Redacted: strs(d["redacted"]), Agent: agent, Cwd: cwd,
			Original: original, OriginalBytes: intOf(d["original_bytes"])})
		im.size += size
		if len(im.lines) > linebatch.MaxLines || im.size > linebatch.MaxBytes {
			return im.flush(ctx, false)
		}
	case session.ListSubagents:
		subagent, _ := d.String("subagent_id")
		agent, cwd := agentOf(d, im.cwd)
		original, _ := d.String("original")
		refused, err := linebatch.Refused(im.store.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: im.id, SubagentID: subagent, Seq: intOf(d["seq"]), Line: d["line"], AccountID: im.accountID, Redacted: strs(d["redacted"]), Agent: agent, Cwd: cwd,
			Original: original, OriginalBytes: intOf(d["original_bytes"])}))
		if err != nil {
			return err
		}
		im.took(&im.n.Subagents, &im.n.ContentLeftOut.SubagentLines, 1-len(refused))
		im.n.TooLarge += len(refused)
	case session.ListBlobs:
		blob := session.Blob{SessionID: im.id, AccountID: im.accountID, Redacted: strs(d["redacted"])}
		blob.BlobType, _ = d.String("blob_type")
		blob.Name, _ = d.String("name")
		blob.Content, _ = d.String("content")
		blob.Encoding, _ = d.String("encoding")
		if err := im.store.UpsertBlob(ctx, blob); err != nil {
			return err
		}
		im.took(&im.n.Blobs, &im.n.ContentLeftOut.Blobs, 1)
	case session.ListHookEvents:
		if !im.events {
			return nil
		}
		doc := session.Doc{}
		for k, v := range d {
			if k != "_id" && k != "enrichments" {
				doc[k] = v
			}
		}
		doc["session_id"], doc["account_id"] = im.id, im.accountID
		if at := timeOf(doc["created_at"]); !at.IsZero() {
			doc["created_at"] = at
		}
		if err := im.store.InsertHookEvent(ctx, doc); err != nil {
			return err
		}
		im.n.HookEvents++
	}
	return nil
}

// took counts n lines or blobs that the store took without an error: as stored, or as left
// out by a store that keeps no content.
func (im *importer) took(stored, leftOut *int, n int) {
	if redact.LeavesContentOut(im.store) {
		stored = leftOut
	}
	*stored += n
}

// flush stores the lines that are waiting. The last batch can still grow, so it
// waits on unless all is set.
func (im *importer) flush(ctx context.Context, all bool) error {
	batches := linebatch.Split(im.lines)
	im.lines, im.size = nil, 0
	if n := len(batches) - 1; !all && n >= 0 {
		im.lines, batches = append(im.lines, batches[n]...), batches[:n]
	}
	for _, batch := range batches {
		refused, err := linebatch.Refused(im.store.UpsertTranscriptLines(ctx, batch))
		if err != nil {
			return err
		}
		im.took(&im.n.Lines, &im.n.ContentLeftOut.Lines, len(batch)-len(refused))
		im.n.TooLarge += len(refused)
	}
	return nil
}
