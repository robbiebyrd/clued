package catchup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// tool is the path of a saved tool result.
func (f *fixture) tool(name string) string { return filepath.Join(f.sessionDir, "tool-results", name) }

// saveAlways makes a run save its state after each thing it stores.
func saveAlways(t *testing.T) {
	was := saveEvery
	saveEvery = 0
	t.Cleanup(func() { saveEvery = was })
}

// sized makes a file of size bytes that takes no room on the disk.
func sized(t *testing.T, path string, size int64) {
	t.Helper()
	write(t, path, "")
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
}

// watched is a store that calls before with the name of each blob it is given.
type watched struct {
	*countingStore
	names  []string
	before func(name string) error
}

func (w *watched) UpsertBlob(ctx context.Context, b session.Blob) error {
	w.names = append(w.names, b.Name)
	if w.before != nil {
		if err := w.before(b.Name); err != nil {
			return err
		}
	}
	return w.countingStore.UpsertBlob(ctx, b)
}

// A file that no store takes is refused by its size, and what comes after it is
// stored. It cannot be read here, so a run that reads it fails.
func TestAFileAboveTheLimitIsNotRead(t *testing.T) {
	f := newFixture(t)
	r, _ := redact.New(nil)
	st := &watched{countingStore: newStore()}
	masked := &redact.Store{Store: st, R: r}
	write(t, f.transcript, lines(2, 0))
	huge, backup := f.tool("a-huge.txt"), filepath.Join(f.fhRoot, f.sid, "a-huge@v1")
	sized(t, huge, 64<<20)
	sized(t, backup, 13<<20) // more than 16 MiB as base64
	for _, path := range []string{huge, backup} {
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
	}
	write(t, f.tool("b.txt"), "b")

	rep := f.mustRun(masked)
	if want := (Report{Lines: 2, Blobs: 1, Refused: 2}); rep != want {
		t.Errorf("report = %+v, want %+v", rep, want)
	}
	if want := []string{"b.txt"}; !reflect.DeepEqual(st.names, want) {
		t.Errorf("the store was given %v, want %v", st.names, want)
	}
	saved := f.state()
	for _, key := range []string{"tool-results/a-huge.txt", "file-history/a-huge@v1"} {
		if _, stamped := saved.Artifacts[key]; !saved.Refused[key] || !stamped {
			t.Errorf("%s is not in the state as refused: %+v", key, saved)
		}
	}
	if rep := f.mustRun(masked); rep != (Report{}) {
		t.Errorf("a second run reports %+v, want nothing", rep)
	}

	if err := os.Chmod(huge, 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, huge, "small now")
	bumpMtime(t, huge)
	if rep := f.mustRun(masked); rep != (Report{Blobs: 1}) || f.state().Refused["tool-results/a-huge.txt"] {
		t.Errorf("after the change: %+v, %+v", rep, f.state())
	}
}

// The state on the disk during each write is what a killed run leaves: all that
// was stored before it, and nothing else.
func TestAKilledRunKeepsWhatItStored(t *testing.T) {
	saveAlways(t)
	f := newFixture(t)
	st := &watched{countingStore: newStore()}
	write(t, f.transcript, lines(3, 0))
	sub := "subagents/agent-a.jsonl"
	write(t, filepath.Join(f.sessionDir, sub), lines(2, 0))
	want := []string{sub}
	for i := range 5 {
		write(t, f.tool(fmt.Sprintf("r%d.txt", i)), strings.Repeat("x", 100+i))
	}
	killed := t.TempDir()
	st.before = func(name string) error {
		saved := f.state()
		if saved.Seq != 3 || saved.Offset != int64(len(lines(3, 0))) {
			t.Errorf("before %s the transcript is at %d, %d", name, saved.Seq, saved.Offset)
		}
		var keys []string
		for key := range saved.Artifacts {
			keys = append(keys, key)
		}
		if slices.Sort(keys); !reflect.DeepEqual(keys, want) {
			t.Errorf("before %s the state has %v, want %v", name, keys, want)
		}
		if name == "r3.txt" {
			data, err := os.ReadFile(filepath.Join(f.stateDir, f.sid+".json"))
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(killed, f.sid+".json"), string(data))
		}
		want = append(want, "tool-results/"+name)
		return nil
	}
	f.mustRun(st)

	next := &watched{countingStore: newStore()}
	f.stateDir = killed
	if rep := f.mustRun(next); rep != (Report{Blobs: 2}) || !reflect.DeepEqual(next.names, []string{"r3.txt", "r4.txt"}) {
		t.Errorf("the run after a killed one: %+v, %v", rep, next.names)
	}
}

// A long transcript and a long subagent file are not sent again either.
func TestAKilledRunKeepsItsBatches(t *testing.T) {
	saveAlways(t)
	f := newFixture(t)
	inner := newStore()
	st := &atBatch{countingStore: inner}
	write(t, f.transcript, lines(1200, 0))
	write(t, filepath.Join(f.sessionDir, "subagents", "agent-a.jsonl"), lines(1200, 0))
	st.lines = func(first int) {
		if got := f.state().Seq; got != first {
			t.Errorf("line %d is sent and the state is at %d", first, got)
		}
	}
	st.subagent = func(first int) {
		if got := f.state().Artifacts["subagents/agent-a.jsonl"]; got.Seq != first || first > 0 && got.Size != -1 {
			t.Errorf("subagent line %d is sent and the state is at %+v", first, got)
		}
	}
	f.mustRun(st)
	if st.calls != 6 {
		t.Errorf("%d batches, want 6", st.calls)
	}
}

type atBatch struct {
	*countingStore
	lines, subagent func(first int)
	calls           int
}

func (s *atBatch) UpsertTranscriptLines(ctx context.Context, l []session.TranscriptLine) error {
	s.calls++
	s.lines(l[0].Seq)
	return s.countingStore.UpsertTranscriptLines(ctx, l)
}

func (s *atBatch) UpsertSubagentLines(ctx context.Context, l []session.SubagentLine) error {
	s.calls++
	s.subagent(l[0].Seq)
	return s.countingStore.UpsertSubagentLines(ctx, l)
}

// What the store refuses is kept as such at once, and a refusal that no longer
// holds goes with the write.
func TestAKilledRunKeepsARefusal(t *testing.T) {
	saveAlways(t)
	f := newFixture(t)
	st := &watched{countingStore: newStore()}
	write(t, f.tool("a.txt"), "a")
	write(t, f.tool("bb.txt"), "bb")
	refused := "a.txt"
	st.before = func(name string) error {
		if name == "bb.txt" {
			if got := f.state().Refused["tool-results/a.txt"]; got != (refused == "a.txt") {
				t.Errorf("refused = %v while the store refuses %q", got, refused)
			}
		}
		if name == refused {
			return fmt.Errorf("413: %w", session.ErrTooLarge)
		}
		return nil
	}
	if rep := f.mustRun(st); rep != (Report{Blobs: 1, Refused: 1}) {
		t.Errorf("report = %+v", rep)
	}
	refused = ""
	write(t, f.tool("bb.txt"), "bbb")
	bumpMtime(t, f.tool("a.txt"))
	bumpMtime(t, f.tool("bb.txt"))
	if rep := f.mustRun(st); rep != (Report{Blobs: 2}) || len(f.state().Refused) != 0 {
		t.Errorf("report = %+v, state %+v", rep, f.state())
	}
}

// A run whose time is over takes no further file, and the next one goes on
// after the last that was stored. The smallest blobs go first, whatever the
// folder, so one that never fits into the time holds up none that does.
func TestARunEndsWithItsTime(t *testing.T) {
	f := newFixture(t)
	st := &watched{countingStore: newStore()}
	write(t, f.transcript, lines(1, 0))
	write(t, f.tool("a-large.txt"), strings.Repeat("x", 1000))
	write(t, f.tool("b.txt"), "b")
	write(t, filepath.Join(f.fhRoot, f.sid, "c@v1"), "cc")
	var end context.CancelFunc
	st.before = func(name string) error {
		if name != "a-large.txt" {
			return nil
		}
		end()
		return context.Canceled
	}
	run := func() (Report, error) {
		var ctx context.Context
		ctx, end = context.WithCancel(context.Background())
		defer end()
		return Run(ctx, st, f.paths(), f.stateDir)
	}
	rep, err := run()
	if !errors.Is(err, context.Canceled) || rep != (Report{Lines: 1, Blobs: 2}) {
		t.Errorf("first run: %+v, %v", rep, err)
	}
	if want := []string{"b.txt", "c@v1", "a-large.txt"}; !reflect.DeepEqual(st.names, want) {
		t.Errorf("the store was given %v, want %v", st.names, want)
	}
	st.names = nil
	write(t, f.tool("d.txt"), strings.Repeat("d", 2000))
	if rep, err := run(); !errors.Is(err, context.Canceled) || rep != (Report{}) || !reflect.DeepEqual(st.names, []string{"a-large.txt"}) {
		t.Errorf("second run: %+v, %v, %v", rep, err, st.names)
	}
}

// A blob that never fits into the time holds up no subagent transcript, however
// long that is: of a transcript each batch that is stored counts.
func TestALargeBlobHoldsUpNoSubagent(t *testing.T) {
	f := newFixture(t)
	st := &watched{countingStore: newStore()}
	write(t, f.tool("large.txt"), strings.Repeat("x", 1000))
	write(t, filepath.Join(f.sessionDir, "subagents", "agent-a.meta.json"), "{}")
	write(t, filepath.Join(f.sessionDir, "subagents", "agent-a.jsonl"), lines(3000, 0))
	ctx, end := context.WithCancel(context.Background())
	defer end()
	st.before = func(name string) error {
		if name == "large.txt" {
			end()
			return context.Canceled
		}
		return nil
	}
	rep, err := Run(ctx, st, f.paths(), f.stateDir)
	if !errors.Is(err, context.Canceled) || rep != (Report{Subagents: 3000, Blobs: 1}) {
		t.Errorf("report = %+v, %v; want 3000 subagent lines and the meta file", rep, err)
	}
}

// The end of the time is reported beside a refusal, which is no error, and once
// when a write that failed says it already.
func TestTheEndOfTheTimeIsReported(t *testing.T) {
	for name, failed := range map[string]error{"with a refusal alone": nil, "with a write that it ended": fmt.Errorf("PUT blobs: %w", context.Canceled)} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			st := &watched{countingStore: newStore()}
			write(t, f.tool("a.txt"), "a")
			write(t, f.tool("bb.txt"), "bb")
			write(t, f.tool("ccc.txt"), "ccc")
			ctx, end := context.WithCancel(context.Background())
			defer end()
			st.before = func(name string) error {
				if name == "a.txt" {
					return session.ErrTooLarge
				}
				end()
				return failed
			}
			rep, err := Run(ctx, st, f.paths(), f.stateDir)
			if !errors.Is(err, context.Canceled) || strings.Count(err.Error(), context.Canceled.Error()) != 1 {
				t.Errorf("err = %v, want the end of the context once", err)
			}
			if rep.Refused != 1 || !f.state().Refused["tool-results/a.txt"] {
				t.Errorf("report = %+v, state %+v", rep, f.state())
			}
		})
	}
}

// A file that is removed after the folder was listed is no error, and leaves
// nothing in the state, also when it was refused before.
func TestAFileThatIsGoneAtItsTurn(t *testing.T) {
	f := newFixture(t)
	st := &watched{countingStore: newStore()}
	gone := f.tool("gone.txt")
	write(t, gone, strings.Repeat("x", 100))
	st.before = func(string) error { return session.ErrTooLarge }
	if f.mustRun(st); !f.state().Refused["tool-results/gone.txt"] {
		t.Fatalf("not refused: %+v", f.state())
	}
	write(t, gone, strings.Repeat("y", 200))
	bumpMtime(t, gone)
	write(t, f.tool("b.txt"), "b")
	st.before = func(string) error { return os.Remove(gone) }
	if rep := f.mustRun(st); rep != (Report{Blobs: 1}) {
		t.Errorf("report = %+v", rep)
	}
	if saved := f.state(); len(saved.Artifacts) != 1 || len(saved.Refused) != 0 {
		t.Errorf("state = %+v, want b.txt alone", saved)
	}
}

// Between two saves a run stores for saveEvery at least, so many small files
// cost few writes of the state.
func TestTheStateIsNotSavedForEachFile(t *testing.T) {
	was := saveEvery
	saveEvery = time.Hour
	t.Cleanup(func() { saveEvery = was })
	f := newFixture(t)
	st := &watched{countingStore: newStore()}
	write(t, f.transcript, lines(1, 0))
	for i := range 50 {
		write(t, f.tool(fmt.Sprintf("r%02d.txt", i)), "x")
	}
	st.before = func(name string) error {
		if saved := f.state(); saved.Seq != 1 || len(saved.Artifacts) != 0 {
			t.Fatalf("before %s: %+v", name, saved)
		}
		return nil
	}
	f.mustRun(st)
	if saved := f.state(); len(saved.Artifacts) != 50 {
		t.Errorf("%d files in the state, want 50", len(saved.Artifacts))
	}
}

// A run that was stopped for longer than a lock holds, as with a computer that
// slept, leaves the state and the lock to the run that took over.
func TestARunThatLostItsLockWritesNoState(t *testing.T) {
	saveAlways(t)
	f := newFixture(t)
	st := &watched{countingStore: newStore()}
	write(t, f.transcript, lines(1, 0))
	write(t, f.tool("a.txt"), "a")
	lock, statePath := filepath.Join(f.stateDir, f.sid+".lock"), filepath.Join(f.stateDir, f.sid+".json")
	theirs := state{Seq: 7, Artifacts: map[string]tail.FileStamp{"tool-results/z.txt": {Size: 1}}}
	st.before = func(string) error {
		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
		write(t, lock, "another run")
		return saveState(statePath, theirs)
	}
	if _, err := f.run(st); !errors.Is(err, errLockLost) {
		t.Errorf("err = %v, want errLockLost", err)
	}
	if got := f.state(); !reflect.DeepEqual(got, theirs) {
		t.Errorf("the state is %+v, want %+v", got, theirs)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Errorf("the lock of the other run: %v", err)
	}
}
