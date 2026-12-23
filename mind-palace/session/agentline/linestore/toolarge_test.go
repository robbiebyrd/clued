package linestore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
			want = []string{method + "[0 1 2] refused", method + "[0]", method + "[1 2] refused", method + "[1] refused", method + "[1]", method + "[2]"}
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

	// Written in parts, a line can be named by the store as well, and another
	// failure ends the write: the caller sends all of it again.
	for _, c := range []struct {
		name   string
		second error
		want   error
		writes int
	}{
		{"named on its own", session.LinesTooLarge{Seqs: []int{1}}, session.LinesTooLarge{Seqs: []int{1}}, 3},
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

// A refused batch is halved until each part is taken, so that a limit on a
// request below the size of a batch, as a proxy has one, does not cost one
// request for each line. The parts go in order, and the lines that the store
// names in one of them are reported with the others.
func TestARefusedBatchIsHalved(t *testing.T) {
	const count = 500
	const first = 1000 // all numbers have four digits, so all lines one size
	// 500 lines are cut nine times, in two parts each, to have one line alone,
	// and that is written once more without its original.
	const perLine = 2*9 + 1
	batch := make([]session.SubagentLine, count)
	for i := range batch {
		batch[i] = withOriginal(first + i)
	}
	for _, method := range []string{"lines", "subagent"} {
		for _, c := range []struct {
			name          string
			limit, writes int
			always, named []int
		}{
			{name: "half a batch fits", limit: count / 2, writes: 3},
			{name: "a quarter fits", limit: count / 4, writes: 7},
			{name: "two lines never do", limit: count, always: []int{first + 3, first + 400}, writes: 1 + 2*perLine},
			{name: "one of them is named", limit: count / 2, always: []int{first + 3}, named: []int{first + 400}, writes: 1 + perLine},
		} {
			fresh(t)
			inner := &parts{limit: c.limit, always: c.always, named: c.named}
			err := tooLargeWrites(Wrap(inner))[method](batch...)
			want := slices.Concat(c.always, c.named)
			slices.Sort(want)
			var named session.LinesTooLarge
			if len(want) == 0 {
				must(t, err)
			} else if !errors.As(err, &named) || !slices.Equal(named.Seqs, want) {
				t.Errorf("%s, %s: err = %v, want the lines %v", method, c.name, err, want)
			}
			if len(inner.stored) != count-len(want) || !slices.IsSorted(inner.stored) {
				t.Errorf("%s, %s: stored %d lines (in order: %v), want %d", method, c.name, len(inner.stored), slices.IsSorted(inner.stored), count-len(want))
			}
			if inner.writes > c.writes {
				t.Errorf("%s, %s: %d writes, want at most %d", method, c.name, inner.writes, c.writes)
			}
		}
	}
}

// One long line among many short ones is alone after a few writes: behind a
// proxy that reads a whole request before it refuses it, each write that still
// holds the line costs a hook the time to send it again.
func TestALongLineIsSoonAlone(t *testing.T) {
	const long = 137
	batch := make([]session.SubagentLine, 500)
	for i := range batch {
		batch[i] = withOriginal(i)
	}
	batch[long].Original, batch[long].OriginalBytes = "", 0
	batch[long].Line = map[string]any{"text": strings.Repeat("x", 1<<20)}
	for _, method := range []string{"lines", "subagent"} {
		fresh(t)
		inner := &parts{limit: len(batch), always: []int{long}}
		err := tooLargeWrites(Wrap(inner))[method](batch...)
		var named session.LinesTooLarge
		if !errors.As(err, &named) || !slices.Equal(named.Seqs, []int{long}) {
			t.Errorf("%s: err = %v, want line %d", method, err, long)
		}
		// All, the lines before it, it with those after it, it alone, it
		// without its record, and those after it.
		if inner.writes != 6 || len(inner.stored) != len(batch)-1 {
			t.Errorf("%s: %d writes stored %d lines, want 6 and %d", method, inner.writes, len(inner.stored), len(batch)-1)
		}
	}
}

// parts takes at most limit lines in a write and none of always, stores a
// write without the lines named and names those.
type parts struct {
	session.Store
	limit, writes int
	always, named []int
	stored        []int
}

func (s *parts) write(seqs []int) error {
	s.writes++
	if len(seqs) > s.limit || slices.ContainsFunc(seqs, func(n int) bool { return slices.Contains(s.always, n) }) {
		return session.ErrTooLarge
	}
	var refused []int
	for _, n := range seqs {
		if slices.Contains(s.named, n) {
			refused = append(refused, n)
			continue
		}
		s.stored = append(s.stored, n)
	}
	if len(refused) > 0 {
		return session.LinesTooLarge{Seqs: refused}
	}
	return nil
}

func (s *parts) UpsertTranscriptLines(_ context.Context, lines []session.TranscriptLine) error {
	var seqs []int
	for _, l := range lines {
		seqs = append(seqs, l.Seq)
	}
	return s.write(seqs)
}

func (s *parts) UpsertSubagentLines(_ context.Context, lines []session.SubagentLine) error {
	var seqs []int
	for _, l := range lines {
		seqs = append(seqs, l.Seq)
	}
	return s.write(seqs)
}
