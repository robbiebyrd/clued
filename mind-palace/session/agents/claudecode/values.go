package claudecode

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"reflect"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// A line comes from JSON or from a store, which may keep its own types for
// objects, arrays and numbers (bson.M, bson.A, int32). The functions here
// read them all; a value of another type reads as absent.

var (
	docType  = reflect.TypeFor[session.Doc]()
	listType = reflect.TypeFor[[]any]()
)

// object is v as an object, nil when it is none.
func object(v any) session.Doc {
	switch m := v.(type) {
	case map[string]any:
		return m
	case session.Doc:
		return m
	case nil, string, bool, float64, []any:
		return nil
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Map && rv.Type().ConvertibleTo(docType) {
		return rv.Convert(docType).Interface().(session.Doc)
	}
	return nil
}

// list is v as a list, nil when it is none.
func list(v any) []any {
	switch l := v.(type) {
	case []any:
		return l
	case nil, string, bool, float64, map[string]any:
		return nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return nil
	}
	if rv.Type().ConvertibleTo(listType) {
		return rv.Convert(listType).Interface().([]any)
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out
}

func str(d session.Doc, key string) string {
	s, _ := d[key].(string)
	return s
}

func has(d session.Doc, key string) bool {
	_, ok := d[key]
	return ok
}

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
		if n, ok := number(d[k]); ok {
			return n, true
		}
	}
	return 0, false
}

// maxNumber is the largest whole number JSON readers agree on. A larger one
// is damage, and a sum of such could overflow.
const maxNumber = 1 << 53

// number is v as a whole number, its fraction cut.
func number(v any) (int, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case int32:
		f = float64(n)
	case int64:
		f = float64(n)
	case json.Number:
		var err error
		if f, err = n.Float64(); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if !(math.Abs(f) <= maxNumber) { // NaN as well
		return 0, false
	}
	return int(f), true
}

// count is v as a counter: 0 for no number and for a negative one.
func count(v any) int64 {
	n, _ := number(v)
	return int64(max(n, 0))
}

// plain is v with the types JSON decodes to, for readers that know no
// others.
func plain(v any) any {
	if m := object(v); m != nil {
		out := make(map[string]any, len(m))
		for k, e := range m {
			out[k] = plain(e)
		}
		return out
	}
	if l := list(v); l != nil {
		out := make([]any, len(l))
		for i, e := range l {
			out[i] = plain(e)
		}
		return out
	}
	if n, ok := number(v); ok {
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
	if m := media(object(b["source"]), kind); m != nil {
		return record.Part{Type: kind, Source: m}
	}
	return record.Part{Type: record.PartData, Data: map[string]any{"type": kind}}
}

// media names what a picture or document block holds, nil when the block
// holds neither data nor an address. A data: address is none: it is the
// bytes themselves.
func media(source session.Doc, kind string) *record.Media {
	m := &record.Media{MediaType: str(source, "media_type")}
	if m.MediaType == "" { // ATIF requires one, an address has none
		m.MediaType = "application/octet-stream"
		if kind == record.PartImage {
			m.MediaType = "image/*"
		}
	}
	if m.URI = str(source, "url"); m.URI != "" {
		if scheme, _, _ := strings.Cut(m.URI, ":"); strings.EqualFold(strings.TrimSpace(scheme), "data") {
			return nil
		}
		return m
	}
	data, ok := source["data"].(string)
	if !ok {
		return nil
	}
	var content io.Reader = strings.NewReader(data)
	if str(source, "type") != "text" {
		content = base64.NewDecoder(base64.StdEncoding, content)
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, content); err != nil {
		return nil
	}
	m.Digest = "urn:sha256:" + hex.EncodeToString(sum.Sum(nil))
	return m
}
