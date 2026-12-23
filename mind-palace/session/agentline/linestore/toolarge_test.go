package linestore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// limited refuses a write that holds a line refuse does not take, as a whole
// and without naming the line, and keeps the lines of the writes it takes.
type limited struct {
	session.Store
	refuse func(l session.SubagentLine) error
	writes []string // the method, the lines and "refused", in order
	stored map[int]session.SubagentLine
}

func (s *limited) write(method string, lines ...session.SubagentLine) error {
	var seqs []int
	var err error
	for _, l := range lines {
		seqs = append(seqs, l.Seq)
		if err == nil {
			err = s.refuse(l)
		}
	}
	call := fmt.Sprint(method, seqs)
	if err != nil {
		s.writes = append(s.writes, call+" refused")
		return err
	}
	s.writes = append(s.writes, call)
	if s.stored == nil {
		s.stored = map[int]session.SubagentLine{}
	}
	for _, l := range lines {
		s.stored[l.Seq] = l
	}
	return nil
}

func (s *limited) UpsertTranscriptLines(_ context.Context, lines []session.TranscriptLine) error {
	subs := make([]session.SubagentLine, len(lines))
	for i, l := range lines {
		subs[i] = session.SubagentLine{SessionID: l.SessionID, Seq: l.Seq, Line: l.Line, Agent: l.Agent, Cwd: l.Cwd, AgentLine: l.AgentLine, Original: l.Original, OriginalBytes: l.OriginalBytes}
	}
	return s.write("lines", subs...)
}

func (s *limited) UpsertSubagentLine(_ context.Context, l session.SubagentLine) error {
	return s.write("one", l)
}

func (s *limited) UpsertSubagentLines(_ context.Context, lines []session.SubagentLine) error {
	return s.write("subagent", lines...)
}

// tooLargeWrites are the three ways to write lines, under the name limited
// gives them. The one for a single line takes the first.
func tooLargeWrites(st session.Store) map[string]func(lines ...session.SubagentLine) error {
	ctx := context.Background()
	return map[string]func(lines ...session.SubagentLine) error{
		"lines": func(lines ...session.SubagentLine) error {
			var out []session.TranscriptLine
			for _, l := range lines {
				out = append(out, session.TranscriptLine{SessionID: l.SessionID, Seq: l.Seq, Line: l.Line, Agent: l.Agent, Cwd: l.Cwd, Original: l.Original, OriginalBytes: l.OriginalBytes})
			}
			return st.UpsertTranscriptLines(ctx, out)
		},
		"subagent": func(lines ...session.SubagentLine) error { return st.UpsertSubagentLines(ctx, lines) },
		"one":      func(lines ...session.SubagentLine) error { return st.UpsertSubagentLine(ctx, lines[0]) },
	}
}

func withOriginal(seq int) session.SubagentLine {
	return session.SubagentLine{SessionID: "s1", Seq: seq, Line: codexLine(), Agent: session.AgentCodex, Cwd: "/work", Original: "the text", OriginalBytes: 9}
}

// refusing refuses the lines whole names while they have an original text or
// a record, and those always names in any case.
func refusing(whole, always []int) *limited {
	return &limited{refuse: func(l session.SubagentLine) error {
		if slices.Contains(always, l.Seq) || slices.Contains(whole, l.Seq) && (l.Original != "" || l.AgentLine != nil) {
			return fmt.Errorf("one of the lines: %w", session.ErrTooLarge)
		}
		return nil
	}}
}

func TestLargeLineIsStoredWithoutItsOriginal(t *testing.T) {
	for method := range tooLargeWrites(nil) {
		fresh(t)
		inner := refusing([]int{1}, nil)
		lines := []session.SubagentLine{withOriginal(1)}
		want := []string{method + "[1] refused", method + "[1]"} // no second try of the same line
		if method != "one" {
			lines = []session.SubagentLine{withOriginal(0), withOriginal(1), withOriginal(2)}
			want = []string{method + "[0 1 2] refused", method + "[0]", method + "[1] refused", method + "[1]", method + "[2]"}
		}
		must(t, tooLargeWrites(Wrap(inner))[method](lines...))
		eq(t, method+": the writes", inner.writes, want)
		got := inner.stored[1]
		if got.Original != "" || got.OriginalBytes != 0 || got.AgentLine != nil {
			t.Errorf("%s: the large line is stored with original %q, length %d, record %v", method, got.Original, got.OriginalBytes, got.AgentLine)
		}
		eq(t, method+": the large line", got.Line, any(codexLine()))
		eq(t, method+": its agent", got.Agent, session.AgentCodex)
		for _, l := range lines {
			if got := inner.stored[l.Seq]; l.Seq != 1 && (got.Original != "the text" || got.OriginalBytes != 9 || got.AgentLine == nil) {
				t.Errorf("%s: line %d beside it is stored as %+v, want it whole", method, l.Seq, got)
			}
		}
		if lines[0].Original == "" {
			t.Errorf("%s: the caller's line was changed", method)
		}
	}
}

func TestLineRefusedTwice(t *testing.T) {
	for method := range tooLargeWrites(nil) {
		fresh(t)
		inner := refusing([]int{3}, []int{1, 4})
		lines, want, stored := []session.SubagentLine{withOriginal(1)}, []int{1}, 0
		if method != "one" {
			lines, want, stored = nil, []int{1, 4}, 4
			for seq := range 6 {
				lines = append(lines, withOriginal(seq))
			}
		}
		err := tooLargeWrites(Wrap(inner))[method](lines...)
		var named session.LinesTooLarge
		if !errors.As(err, &named) || !errors.Is(err, session.ErrTooLarge) {
			t.Fatalf("%s: err = %v, want LinesTooLarge", method, err)
		}
		eq(t, method+": the lines it names", named.Seqs, want)
		eq(t, method+": the other lines stored", len(inner.stored), stored)
	}
}

// A server names the lines after it has tried them again itself, and what is
// no matter of size is not tried again either.
func TestOnlyAnUnnamedLineIsTriedAgain(t *testing.T) {
	boom := errors.New("connection reset")
	for name, refusal := range map[string]error{"named": session.LinesTooLarge{Seqs: []int{0}}, "another failure": boom} {
		for method := range tooLargeWrites(nil) {
			fresh(t)
			inner := &limited{refuse: func(session.SubagentLine) error { return refusal }}
			err := tooLargeWrites(Wrap(inner))[method](withOriginal(0))
			eq(t, name+", "+method+": the error", err, refusal)
			eq(t, name+", "+method+": the writes", inner.writes, []string{method + "[0] refused"})
		}
	}

	// Written line by line, a line can be named by the store as well, and
	// another failure ends the write: the caller sends all of it again.
	for _, c := range []struct {
		name   string
		second error
		want   error
		writes int
	}{
		{"named on its own", session.LinesTooLarge{Seqs: []int{1}}, session.LinesTooLarge{Seqs: []int{1}}, 4},
		{"fails on its own", boom, boom, 3},
	} {
		fresh(t)
		inner := &limited{}
		inner.refuse = func(l session.SubagentLine) error {
			switch {
			case len(inner.writes) == 0:
				return session.ErrTooLarge
			case l.Seq == 1:
				return c.second
			}
			return nil
		}
		err := tooLargeWrites(Wrap(inner))["lines"](withOriginal(0), withOriginal(1), withOriginal(2))
		eq(t, c.name+": the error", err, c.want)
		eq(t, c.name+": the number of writes", len(inner.writes), c.writes)
	}
}
