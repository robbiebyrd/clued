package claudecode_test

import (
	"encoding/json"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/agentlinetest"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// checkRecord fails unless the record of the line, whatever the line is,
// holds valid events only and can be stored. A panic of the adapter fails
// the test too: agentline.Decode, which contains it, is not used here.
func checkRecord(t *testing.T, seq int, line any) {
	t.Helper()
	r := claudecode.Decode(seq, line)
	fail := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatalf("%v\nline %s\nrecord %s", err, jsonText(t, line), jsonText(t, r))
		}
	}
	fail(agentlinetest.Validate(r))
	for _, e := range r.Events {
		if s := e.Step; s != nil {
			s.ShownRole()
			s.Text()
		}
	}
	_, err := bson.Marshal(r.Stored())
	fail(err)
}

func FuzzDecode(f *testing.F) {
	for _, l := range fixture(f) {
		f.Add(l.text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		checkRecord(t, 7, tail.DecodeLine(text))
	})
}

// TestDamagedLines breaks each fixture line many times, always in the same
// ways: a value is dropped, moved, or replaced by one of another type.
func TestDamagedLines(t *testing.T) {
	const rounds = 60
	rnd := rand.New(rand.NewPCG(41, 291))
	lines := fixture(t)
	var parts []any // values of the fixture, to put in the wrong places
	for _, l := range lines {
		walk(l.line, func(v any) { parts = append(parts, v) })
	}
	changed := 0
	for _, l := range lines {
		for range rounds {
			line := tail.DecodeLine(l.text)
			for range 1 + rnd.IntN(4) {
				line = damage(rnd, line, parts)
			}
			if jsonText(t, line) != jsonText(t, l.line) {
				changed++
			}
			checkRecord(t, l.seq, line)
		}
	}
	if total := len(lines) * rounds; changed < total*3/4 {
		t.Errorf("only %d of %d lines were changed", changed, total)
	}
}

func walk(v any, visit func(any)) {
	visit(v)
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			walk(e, visit)
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			walk(v[k], visit)
		}
	}
}

// oddValues are of every type a decoder gives, wrong nearly anywhere.
var oddValues = []any{
	nil, true, false, "", " ", "text", "seq:1#1", "\x00\xff", 0.0, -1.0, 1.5, 1e300, int32(-7), int64(1 << 62), json.Number("9e99"),
	[]any{}, []any{nil}, []any{"a", 1.0, map[string]any{}}, map[string]any{}, map[string]any{"type": "text"},
	map[string]any{"type": 5.0, "text": []any{}}, bson.A{bson.M{"type": "tool_use"}}, bson.M{"type": "tool_result"},
	bson.D{{Key: "type", Value: "text"}}, []string{"a"}, []byte("bytes"),
}

// damage changes one value of the line at random.
func damage(rnd *rand.Rand, line any, parts []any) any {
	pick := func() any {
		if rnd.IntN(3) == 0 {
			return clone(parts[rnd.IntN(len(parts))])
		}
		return clone(oddValues[rnd.IntN(len(oddValues))])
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
			v[k] = damage(rnd, v[k], parts)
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
			v[i] = damage(rnd, v[i], parts)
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

// TestEveryPartOfALineAlone gives the adapter each value of the fixture as
// if it were a whole line or a whole message.
func TestEveryPartOfALineAlone(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range fixture(t) {
		walk(l.line, func(v any) {
			if text := jsonText(t, v); seen[text] {
				return
			} else {
				seen[text] = true
			}
			checkRecord(t, l.seq, v)
			for _, typ := range []string{"user", "assistant", "system"} {
				checkRecord(t, l.seq, map[string]any{"type": typ, "message": v, "toolUseResult": v})
				checkRecord(t, l.seq, map[string]any{"type": typ, "message": map[string]any{"role": "user", "content": v}, "toolUseResult": v})
			}
		})
	}
	for _, v := range oddValues {
		checkRecord(t, 0, v)
	}
}
