package claudecode

import (
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// firstOf is the first of the keys with a value.
func firstOf(d session.Doc, keys ...string) any {
	for _, k := range keys {
		if d[k] != nil {
			return d[k]
		}
	}
	return nil
}

// firstNumber is the first of the keys with a number.
func firstNumber(d session.Doc, keys ...string) (int, bool) {
	for _, k := range keys {
		if n, ok := value.Number(d[k]); ok {
			return n, true
		}
	}
	return 0, false
}

// plain is v with the types JSON decodes to, for readers that know no
// others.
func plain(v any) any {
	if m := value.Object(v); m != nil {
		out := make(map[string]any, len(m))
		for k, e := range m {
			out[k] = plain(e)
		}
		return out
	}
	if l := value.List(v); l != nil {
		out := make([]any, len(l))
		for i, e := range l {
			out[i] = plain(e)
		}
		return out
	}
	if n, ok := value.Number(v); ok {
		return n
	}
	return v
}

// otherPart is the part of a block that is no text, thought or call. A
// block without a part of its own in ATIF is kept as it is: the excerpts of
// the published events read any text it holds.
func otherPart(b session.Doc, kind string) record.Part {
	if kind != record.PartImage && kind != record.PartDocument {
		return record.Part{Type: record.PartData, Data: b}
	}
	if m := value.Media(value.Object(b["source"]), kind); m != nil {
		return record.Part{Type: kind, Source: m}
	}
	return record.Part{Type: record.PartData, Data: map[string]any{"type": kind}}
}
