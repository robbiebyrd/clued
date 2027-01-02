package catchup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// hook is an Exclusion as a new process has it.
func (f *fixture) hook(folders ...string) *Exclusion {
	return NewExclusion(folders, f.projects, f.stateDir)
}

func (f *fixture) event(cwd string) session.Doc {
	return session.Doc{"session_id": f.sid, "cwd": cwd, "transcript_path": f.transcript}
}

func inFolder(cwd string, n int) string {
	return strings.Repeat(`{"type":"user","cwd":"`+cwd+`","message":{"role":"user","content":"`+strings.Repeat("x", 200)+`"}}`+"\n", n)
}

// A look that is cut off goes on where it was, in another process, so that a long
// transcript is judged after some hooks.
func TestALookThatIsCutOffGoesOn(t *testing.T) {
	for _, last := range []string{"/work", "/secret"} {
		t.Run(last, func(t *testing.T) {
			f := newFixture(t)
			write(t, f.transcript, inFolder("/work", 6000)+inFolder(last, 1))
			at, cut := int64(0), 0
			for budget := time.Millisecond; ; budget += 2 * time.Millisecond {
				ctx, cancel := context.WithTimeout(t.Context(), budget)
				err := f.hook("/secret").MayStore(ctx, f.event("/work"))
				cancel()
				if !errors.Is(err, ErrUntold) {
					if want := map[string]error{"/work": nil, "/secret": codex.ErrExcluded}[last]; !errors.Is(err, want) {
						t.Errorf("MayStore: %v, want %v", err, want)
					}
					break
				}
				cut++
				if st := f.state(); st.Looked != nil {
					now := st.Looked.Files["-home-me-repo/"+f.sid+".jsonl"]
					if now.Offset < at || now.Size != unread {
						t.Errorf("look %d: %+v after %d", cut, now, at)
					}
					at = now.Offset
				}
			}
			if cut == 0 {
				t.Error("no look was cut off")
			}
		})
	}
	// The part before the kept offset is not read: it would exclude the session.
	f := newFixture(t)
	first := inFolder("/secret", 1)
	write(t, f.transcript, first+inFolder("/work", 1))
	mkdir(t, f.stateDir)
	kept := state{Looked: &looked{Rules: rulesHash([]string{"/secret"}), Reading: reading, Files: map[string]tail.FileStamp{
		"-home-me-repo/" + f.sid + ".jsonl": {Size: unread, Offset: int64(len(first))}}}}
	if err := saveState(filepath.Join(f.stateDir, f.sid+".json"), kept); err != nil {
		t.Fatal(err)
	}
	if err := f.hook("/secret").MayStore(t.Context(), f.event("/work")); err != nil {
		t.Errorf("a look from the kept offset: %v", err)
	}
	if err := f.hook("/secret", "/other").MayStore(t.Context(), f.event("/work")); !errors.Is(err, codex.ErrExcluded) {
		t.Errorf("a look under other rules: %v", err)
	}
	// An older clued did not read all the folders that a line can name.
	older := newFixture(t)
	write(t, older.transcript, first+inFolder("/work", 1))
	mkdir(t, older.stateDir)
	kept.Looked.Reading = 0
	if err := saveState(filepath.Join(older.stateDir, older.sid+".json"), kept); err != nil {
		t.Fatal(err)
	}
	if err := older.hook("/secret").MayStore(t.Context(), older.event("/work")); !errors.Is(err, codex.ErrExcluded) {
		t.Errorf("a look of an older version: %v", err)
	}
}

// What is looked through is not read again, and a state of the catch-up keeps its
// place when a look is kept in it.
func TestALookReadsOnlyWhatIsNew(t *testing.T) {
	f := newFixture(t)
	// Longer than keepAfter.
	write(t, f.transcript, strings.ReplaceAll(inFolder("/work", 300), "x", strings.Repeat("x", 25)))
	if err := f.hook("/secret").MayStore(t.Context(), f.event("/work")); err != nil {
		t.Fatal(err)
	}
	if st := f.state(); st.Looked == nil || st.Offset != 0 {
		t.Fatalf("state = %+v, want the long look kept", st)
	}
	p := f.paths()
	p.Exclusion = f.hook("/secret")
	if rep, err := Run(t.Context(), memsession.New(), p, f.stateDir); err != nil || rep.Lines != 300 {
		t.Fatalf("%+v, %v", rep, err)
	}
	before := f.state()
	appendTo(t, f.transcript, inFolder("/work", 3))
	e := f.hook("/secret")
	read, err := e.look(t.Context(), f.sid, f.transcript)
	if want := int64(len(inFolder("/work", 3))); err != nil || read != want {
		t.Errorf("read %d bytes, %v, want %d", read, err, want)
	}
	e.keep(f.sid)
	if st := f.state(); st.Offset != before.Offset || st.Seq != 300 || st.Looked.Files["-home-me-repo/"+f.sid+".jsonl"].Offset <= before.Offset {
		t.Errorf("state = %+v after %+v", st, before)
	}
	if read, err := e.look(t.Context(), f.sid, f.transcript); read != 0 || err != nil {
		t.Errorf("read %d bytes again, %v", read, err)
	}
}

// enters is a store in whose first write the session enters an excluded folder, as
// another hook finds.
type enters struct {
	session.Store
	found func()
	lines int
}

func (s *enters) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	s.lines += len(lines)
	s.found()
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func TestARunStopsWhenAnotherHookFindsTheSession(t *testing.T) {
	f := newFixture(t)
	write(t, f.transcript, inFolder("/work", 1200))
	st := &enters{Store: memsession.New(), found: func() {
		if err := f.hook("/secret").MayStore(context.Background(), f.event("/secret")); !errors.Is(err, codex.ErrExcluded) {
			t.Errorf("MayStore: %v", err)
		}
	}}
	p := f.paths()
	p.Exclusion = f.hook("/secret")
	if _, err := Run(t.Context(), st, p, f.stateDir); !errors.Is(err, codex.ErrExcluded) || st.lines != 500 {
		t.Errorf("%d lines sent, %v; want the first batch", st.lines, err)
	}
}

// The folder of the session's record is asked for only when it is needed.
func TestTheFolderOfTheRecord(t *testing.T) {
	f := newFixture(t)
	asked := 0
	e := f.hook("/secret")
	e.Cwd = func(context.Context, string) (string, error) { asked++; return "", errors.New("the server is down") }
	write(t, f.transcript, inFolder("/work", 1))
	if err := e.MayStore(t.Context(), f.event("/work")); err != nil || asked != 0 {
		t.Errorf("%v, asked %d times", err, asked)
	}
	e = f.hook("/secret")
	e.Cwd = func(context.Context, string) (string, error) { asked++; return "", errors.New("the server is down") }
	if err := e.MayStore(t.Context(), f.event("")); !errors.Is(err, ErrUntold) || asked != 1 {
		t.Errorf("%v, asked %d times", err, asked)
	}
}

// The MCP server asks for some calls at once.
func TestAnExclusionIsSafeForConcurrentUse(t *testing.T) {
	f := newFixture(t)
	write(t, f.transcript, inFolder("/work", 50))
	e := f.hook("/secret")
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if err := e.MayStore(context.Background(), f.event("/work")); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	appendTo(t, f.transcript, inFolder("/secret", 1))
	for range 8 {
		all.Go(func() {
			if err := e.MayStore(context.Background(), f.event("/work")); !errors.Is(err, codex.ErrExcluded) {
				t.Error(err)
			}
		})
	}
	all.Wait()
}

func TestWhatAnExclusionDoesNotJudge(t *testing.T) {
	if NewExclusion(nil, "/p", "/s") != nil {
		t.Error("an Exclusion without excludePaths")
	}
	f := newFixture(t)
	write(t, f.transcript, inFolder("/secret", 1))
	e := f.hook("/secret")
	event := f.event("/secret")
	event["clued_agent"] = session.AgentCodex
	if err := e.MayStore(t.Context(), event); err != nil {
		t.Error(err)
	}
	if err := e.MayStore(t.Context(), session.Doc{"session_id": "../x", "cwd": "/secret"}); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(f.stateDir)); err == nil {
		t.Error("something is kept")
	}
}
