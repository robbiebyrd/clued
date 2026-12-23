package claudecode_test

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/claudecode"
)

// kinds is how a decoder may represent the numbers, lists and objects of a
// line.
type kinds struct {
	number func(float64) any
	list   func([]any) any
	object func(map[string]any) any
}

func whole[T int | int32 | int64](f float64) any {
	if f != math.Trunc(f) || float64(T(f)) != f {
		return f
	}
	return T(f)
}

func convert(v any, k kinds) any {
	switch v := v.(type) {
	case float64:
		return k.number(v)
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = convert(e, k)
		}
		return k.list(out)
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, e := range v {
			out[key] = convert(e, k)
		}
		return k.object(out)
	}
	return v
}

// TestDecodedTypes gives the adapter every fixture line with the types
// other decoders leave in it: the record stays the same.
func TestDecodedTypes(t *testing.T) {
	for name, k := range map[string]kinds{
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
	} {
		t.Run(name, func(t *testing.T) {
			for _, l := range fixture(t) {
				want := jsonText(t, claudecode.Decode(l.seq, l.line))
				if got := jsonText(t, claudecode.Decode(l.seq, convert(l.line, k))); got != want {
					t.Errorf("%s\n got %s\nwant %s", l.name, got, want)
				}
			}
		})
	}
}

// TestDamagedNumbers has the numbers no counter can hold.
func TestDamagedNumbers(t *testing.T) {
	for name, tc := range map[string]struct {
		value any
		want  int64
	}{
		"a fraction":           {1.9, 1},
		"negative":             {-5.0, 0},
		"a text":               {"5", 0},
		"too large":            {1e300, 0},
		"not a number":         {math.NaN(), 0},
		"infinite":             {math.Inf(1), 0},
		"the largest int64":    {int64(math.MaxInt64), 0},
		"a json.Number":        {json.Number("12"), 12},
		"no json.Number":       {json.Number("twelve"), 0},
		"a huge json.Number":   {json.Number("1e999"), 0},
		"a list":               {[]any{5.0}, 0},
		"the largest it reads": {float64(1 << 53), 1 << 53},
	} {
		line := map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
			"usage": map[string]any{"output_tokens": tc.value}}}
		if got := claudecode.Decode(0, line).Events[0].Step.Metrics.OutputTokens; got != tc.want {
			t.Errorf("%s: %d tokens, want %d", name, got, tc.want)
		}
	}
}

// TestNoBytesOfMedia has the bytes of a picture in each place a line can
// hold them: the record has none of them.
func TestNoBytesOfMedia(t *testing.T) {
	found := 0
	for _, l := range fixture(t) {
		if !strings.Contains(l.text, "iVBORw0KGgo=") {
			continue
		}
		found++
		if got := jsonText(t, claudecode.Decode(l.seq, l.line)); strings.Contains(got, "iVBORw0KGgo=") {
			t.Errorf("%s: the picture is in the record %s", l.name, got)
		}
	}
	if found < 2 {
		t.Errorf("only %d lines of the fixture hold a picture", found)
	}
}
