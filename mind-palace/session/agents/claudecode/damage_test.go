package claudecode_test

import (
	"math/rand/v2"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/agentlinetest"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// checkRecord checks the record of the line, whatever the line is. A panic
// of the adapter fails the test too: agentline.Decode, which contains it, is
// not used here.
func checkRecord(t *testing.T, seq int, line any) {
	t.Helper()
	agentlinetest.Check(t, line, claudecode.Decode(seq, line))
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
		agentlinetest.Walk(l.line, func(v any) { parts = append(parts, v) })
	}
	changed := 0
	for _, l := range lines {
		for range rounds {
			line := tail.DecodeLine(l.text)
			for range 1 + rnd.IntN(4) {
				line = agentlinetest.Damage(rnd, line, parts)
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

// TestEveryPartOfALineAlone gives the adapter each value of the fixture as
// if it were a whole line or a whole message.
func TestEveryPartOfALineAlone(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range fixture(t) {
		agentlinetest.Walk(l.line, func(v any) {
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
	for _, v := range agentlinetest.OddValues {
		checkRecord(t, 0, v)
	}
}
