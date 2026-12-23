package catchup

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

// bigLine is a line of about n bytes.
func bigLine(n int) string {
	return fmt.Sprintf("{\"text\":%q}\n", strings.Repeat("x", n))
}

// A line that is too large in any form is counted and passed: the rest of
// the session is stored, and the line is not sent again.
func TestSessionGoesOn(t *testing.T) {
	f := newFixture(t)
	st := newStore()
	limited := linestore.Wrap(sessiontest.WithLineLimit(st, 4096))
	content := lines(2, 0) + bigLine(5000) + lines(2, 3)
	write(t, f.transcript, content)
	sub := filepath.Join(f.sessionDir, "subagents", "agent-a.jsonl")
	write(t, sub, lines(1, 0)+bigLine(5000)+bigLine(6000)+lines(1, 3))

	rep := f.mustRun(limited)
	if want := (Report{Lines: 4, Subagents: 2, TooLarge: 3}); rep != want {
		t.Errorf("report = %+v, want %+v", rep, want)
	}
	if got := seqs(storedLines(t, st, f.sid)); !reflect.DeepEqual(got, []int{0, 1, 3, 4}) {
		t.Errorf("stored lines %v, want 0, 1, 3 and 4", got)
	}
	if st.mu.Lock(); !reflect.DeepEqual(st.subSeqs, []int{0, 3}) {
		t.Errorf("stored subagent lines %v, want 0 and 3", st.subSeqs)
	}
	st.mu.Unlock()
	saved := f.state()
	if saved.Offset != int64(len(content)) || saved.Seq != 5 {
		t.Errorf("the state is at offset %d and line %d, want %d and 5", saved.Offset, saved.Seq, len(content))
	}
	if len(saved.Refused) != 0 {
		t.Errorf("the subagent file is recorded as refused: %v", saved.Refused)
	}

	before, subBefore, _ := st.calls()
	if rep := f.mustRun(limited); rep != (Report{}) {
		t.Errorf("a second run reports %+v, want nothing", rep)
	}
	if after, subAfter, _ := st.calls(); after != before || subAfter != subBefore {
		t.Error("the second run sent lines again")
	}

	appendTo(t, f.transcript, lines(1, 5))
	appendTo(t, sub, lines(1, 4))
	bumpMtime(t, sub)
	if rep, want := f.mustRun(limited), (Report{Lines: 1, Subagents: 1}); rep != want {
		t.Errorf("after new lines the report is %+v, want %+v", rep, want)
	}
	if got := seqs(storedLines(t, st, f.sid)); !reflect.DeepEqual(got, []int{0, 1, 3, 4, 5}) {
		t.Errorf("stored lines %v, want the new one as 5", got)
	}
}

func TestRunCutsBatchesByBytes(t *testing.T) {
	f := newFixture(t)
	st := newStore()
	part := bigLine(linebatch.MaxBytes * 2 / 5)
	write(t, f.transcript, part+part+part+bigLine(linebatch.MaxBytes)+part)
	if rep := f.mustRun(st); rep.Lines != 5 {
		t.Errorf("report = %+v, want 5 lines", rep)
	}
	if want := []int{2, 1, 1, 1}; !reflect.DeepEqual(st.batchSizes, want) {
		t.Errorf("batches of %v lines, want %v", st.batchSizes, want)
	}
}
