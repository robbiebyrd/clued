package agentlinetest

import (
	"encoding/json"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// Check fails the test unless r, the record of the line, holds valid events
// only and can be stored. The line may be anything.
func Check(t testing.TB, line any, r record.Record) {
	t.Helper()
	fail := func(err error) {
		if err != nil {
			t.Helper()
			lineText, _ := json.Marshal(line)
			recordText, _ := json.Marshal(r)
			t.Fatalf("%v\nline %s\nrecord %s", err, lineText, recordText)
		}
	}
	fail(Validate(r))
	for _, e := range r.Events {
		if s := e.Step; s != nil {
			s.ShownRole()
			s.Text()
		}
	}
	_, err := bson.Marshal(r.Stored())
	fail(err)
}

// Walk visits v and every value in it, always in the same order.
func Walk(v any, visit func(any)) {
	visit(v)
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			Walk(e, visit)
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			Walk(v[k], visit)
		}
	}
}

// OddValues are of every type a decoder gives, wrong nearly anywhere.
var OddValues = []any{
	nil, true, false, "", " ", "text", "seq:1#1", "\x00\xff", 0.0, -1.0, 1.5, 1e300, int32(-7), int64(1 << 62), json.Number("9e99"),
	[]any{}, []any{nil}, []any{"a", 1.0, map[string]any{}}, map[string]any{}, map[string]any{"type": "text"},
	map[string]any{"type": 5.0, "text": []any{}}, bson.A{bson.M{"type": "tool_use"}}, bson.M{"type": "tool_result"},
	bson.D{{Key: "type", Value: "text"}}, []string{"a"}, []byte("bytes"),
}

// Damage changes one value of the line at random: it is dropped, moved, or
// replaced by an odd value or by one of parts.
func Damage(rnd *rand.Rand, line any, parts []any) any {
	pick := func() any {
		if rnd.IntN(3) == 0 {
			return clone(parts[rnd.IntN(len(parts))])
		}
		return clone(OddValues[rnd.IntN(len(OddValues))])
	}
	switch v := line.(type) {
	case map[string]any:
		if len(v) == 0 {
			break
		}
		keys := slices.Sorted(maps.Keys(v))
		k := keys[rnd.IntN(len(keys))]
		switch rnd.IntN(6) {
		case 0:
			delete(v, k)
		case 1:
			v[k] = pick()
		case 2:
			other := keys[rnd.IntN(len(keys))]
			v[k], v[other] = v[other], v[k]
		default: // most of what matters is further in
			v[k] = Damage(rnd, v[k], parts)
		}
		return v
	case []any:
		if len(v) == 0 {
			break
		}
		i := rnd.IntN(len(v))
		switch rnd.IntN(6) {
		case 0:
			return slices.Delete(v, i, i+1)
		case 1:
			v[i] = pick()
		case 2:
			return append(v, clone(v[i]))
		default:
			v[i] = Damage(rnd, v[i], parts)
		}
		return v
	}
	return pick()
}

// clone keeps a damaged line from holding one value twice, or itself.
func clone(v any) any {
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = clone(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			out[k] = clone(e)
		}
		return out
	}
	return v
}

// Types is how a decoder may represent the numbers, lists and objects of a
// line.
type Types struct {
	number func(float64) any
	list   func([]any) any
	object func(map[string]any) any
}

// DecodedTypes are those of the decoders in use, by a name for the test.
var DecodedTypes = map[string]Types{
	"int32, bson.A, bson.M": {whole[int32], func(l []any) any { return bson.A(l) }, func(m map[string]any) any { return bson.M(m) }},
	"int64, session.Doc":    {whole[int64], func(l []any) any { return l }, func(m map[string]any) any { return session.Doc(m) }},
	"int, slices of objects": {whole[int], func(l []any) any {
		var docs []session.Doc
		for _, e := range l {
			m, ok := e.(map[string]any)
			if !ok {
				return l
			}
			docs = append(docs, m)
		}
		return docs
	}, func(m map[string]any) any { return m }},
	"json.Number": {func(f float64) any { return json.Number(strconv.FormatFloat(f, 'f', -1, 64)) },
		func(l []any) any { return l }, func(m map[string]any) any { return m }},
}

func whole[T int | int32 | int64](f float64) any {
	if f != math.Trunc(f) || float64(T(f)) != f {
		return f
	}
	return T(f)
}

// Convert is v, as encoding/json decodes it, with the types of k.
func Convert(v any, k Types) any {
	switch v := v.(type) {
	case float64:
		return k.number(v)
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = Convert(e, k)
		}
		return k.list(out)
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, e := range v {
			out[key] = Convert(e, k)
		}
		return k.object(out)
	}
	return v
}
