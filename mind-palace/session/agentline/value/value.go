// Package value reads the values of a transcript line for the adapters of
// agentline. A line comes from JSON or from a store, which may keep its own
// types for objects, arrays and numbers (bson.M, bson.A, int32). The
// functions here read them all; a value of another type reads as absent.
package value

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

var (
	docType  = reflect.TypeFor[session.Doc]()
	listType = reflect.TypeFor[[]any]()
)

// Object is v as an object, nil when it is none.
func Object(v any) session.Doc {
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

// List is v as a list, nil when it is none.
func List(v any) []any {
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

// Str is the text at key, "" when there is none.
func Str(d session.Doc, key string) string {
	s, _ := d[key].(string)
	return s
}

// LineFolder is the folder that a line of a transcript names, "" for none: its cwd, or for
// a relocated line of Claude Code the one that the session works in from there on. By it a
// line goes out under the settings of its repository (tail.Router), and is judged by
// excludePaths (codex.LineFolders).
func LineFolder(line session.Doc) string {
	if Str(line, "type") == "relocated" {
		if dir := Str(line, "relocatedCwd"); dir != "" {
			return dir
		}
	}
	return Str(line, "cwd")
}

// Has reports whether the key is there, whatever its value.
func Has(d session.Doc, key string) bool {
	_, ok := d[key]
	return ok
}

// maxNumber is the largest whole number JSON readers agree on. A larger one
// is damage, and a sum of such could overflow.
const maxNumber = 1 << 53

// Number is v as a whole number, its fraction cut.
func Number(v any) (int, bool) {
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

// Count is v as a counter: 0 for no number and for a negative one.
func Count(v any) int64 {
	n, _ := Number(v)
	return int64(max(n, 0))
}

// Media names what a block of the kind (a media type of record.Part) holds,
// nil when it holds neither data nor an address: media_type, url, and data
// in base64 or, when type is "text", as it is. A data: address is none: it
// is the bytes themselves.
func Media(source session.Doc, kind string) *record.Media {
	m := &record.Media{MediaType: Str(source, "media_type")}
	if m.MediaType == "" { // ATIF requires one, an address has none
		m.MediaType = "application/octet-stream"
		if kind == record.PartImage || kind == record.PartAudio {
			m.MediaType = kind + "/*"
		}
	}
	if m.URI = Str(source, "url"); m.URI != "" {
		if scheme, _, _ := strings.Cut(m.URI, ":"); strings.EqualFold(strings.TrimSpace(scheme), "data") {
			return nil
		}
		return m
	}
	data, ok := source["data"].(string)
	if !ok {
		return nil
	}
	m.Data, m.Plain = &data, Str(source, "type") == "text"
	return m
}
