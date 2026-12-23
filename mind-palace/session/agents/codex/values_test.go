package codex_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/agentlinetest"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
)

// TestDecodedTypes gives the adapter every fixture line with the types
// other decoders leave in it: the record stays the same.
func TestDecodedTypes(t *testing.T) {
	for name, types := range agentlinetest.DecodedTypes {
		t.Run(name, func(t *testing.T) {
			for _, l := range fixture(t) {
				want := jsonText(t, codex.Decode(l.seq, l.line))
				if got := jsonText(t, codex.Decode(l.seq, agentlinetest.Convert(l.line, types))); got != want {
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
		"the largest int64":    {int64(math.MaxInt64), 0},
		"a json.Number":        {json.Number("12"), 12},
		"the largest it reads": {float64(1 << 53), 1 << 53},
	} {
		line := map[string]any{"type": "token_usage_record", "payload": map[string]any{"usage": map[string]any{"output_tokens": tc.value}}}
		if got := codex.Decode(0, line).Events[0].Step.Metrics.OutputTokens; got != tc.want {
			t.Errorf("%s: %d tokens, want %d", name, got, tc.want)
		}
		end := map[string]any{"type": "event_msg", "payload": map[string]any{"type": "item_completed", "completed_at_ms": tc.value,
			"item": map[string]any{"type": "CommandExecution", "id": "exec-1", "command": []any{"ls"}, "exit_code": tc.value}}}
		checkRecord(t, 0, end)
	}
}

// TestNoBytesOfMedia has the bytes of a picture in each place a line can
// hold them: the record has none of them.
func TestNoBytesOfMedia(t *testing.T) {
	const picture, sound = "iVBORw0KGgo=", "UklGRg=="
	found := 0
	for _, l := range fixture(t) {
		if !strings.Contains(l.text, picture) && !strings.Contains(l.text, sound) {
			continue
		}
		found++
		if got := jsonText(t, codex.Decode(l.seq, l.line)); strings.Contains(got, picture) || strings.Contains(got, sound) {
			t.Errorf("%s: the bytes are in the record %s", l.name, got)
		}
	}
	if found < 6 {
		t.Errorf("only %d lines of the fixture hold a picture or a sound", found)
	}
}
