package catchup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

func (w *writesOf) UpsertBlob(ctx context.Context, b session.Blob) error {
	w.note(w.folder, "blob:"+b.Name)
	return w.Store.UpsertBlob(ctx, b)
}

// blobRun is a session whose folder at, /own at first, has the event's store. run catches it up, and
// gives the blobs written, as "<folder> <name>", sorted. "" is the store for what no
// folder can be told for.
type blobRun struct {
	*fixture
	t      *testing.T
	untold map[string]error
	over   error
	last   bool // the run is of the session's last hook
	fails  bool // the uploads of blobs
	at     string
	store  *countingStore
}

func newBlobRun(t *testing.T) *blobRun {
	return &blobRun{fixture: newFixture(t), t: t, untold: map[string]error{}, at: "/own", store: newStore()}
}

func (b *blobRun) run() (blobs []string, err error) {
	b.t.Helper()
	own := &writesOf{failsBlobs{b.store, b.fails}, strings.TrimPrefix(b.at, "/"), func(folder, write string) {
		if name, is := strings.CutPrefix(write, "blob:"); is {
			blobs = append(blobs, folder+" "+name)
		}
	}}
	each := storeOfEach(failsBlobs{b.store, b.fails}, b.untold, own.note)
	p := b.paths()
	p.StoreFor = func(ctx context.Context, cwd string) (session.Store, error) {
		if cwd == b.at {
			return own, nil
		}
		return each(ctx, cwd)
	}
	p.Over, p.Last = func() error { return b.over }, b.last
	_, err = Run(context.Background(), own, p, b.stateDir)
	slices.Sort(blobs)
	return blobs, err
}

// failsBlobs is a store that takes no blob while fails is set.
type failsBlobs struct {
	session.Store
	fails bool
}

func (f failsBlobs) UpsertBlob(ctx context.Context, b session.Blob) error {
	if f.fails {
		return errors.New("the server is away")
	}
	return f.Store.UpsertBlob(ctx, b)
}

func (b *blobRun) want(where string, want ...string) {
	b.t.Helper()
	got, err := b.run()
	if slices.Sort(want); err != nil || !slices.Equal(got, want) {
		b.t.Errorf("%s: blobs = %q, %v; want %q", where, got, err, want)
	}
}

// result and history write a file that is a minute old, which waits no more for a line that
// none names it in; only that of a call does.
func (b *blobRun) result(name string) { b.resultOf(name, time.Minute) }
func (b *blobRun) history(name string) {
	b.file(filepath.Join(b.fhRoot, b.sid, name), time.Minute)
}

func (b *blobRun) resultOf(name string, age time.Duration) {
	b.t.Helper()
	b.file(filepath.Join(b.sessionDir, "tool-results", name), age)
}

func (b *blobRun) file(path string, age time.Duration) {
	b.t.Helper()
	write(b.t, path, "x")
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		b.t.Fatal(err)
	}
}

const (
	backupOfB = "0123456789abcdef@v1"
	backupOfA = "fedcba9876543210@v2"
)

// says is a line of the folder cwd, "" for none, with the JSON fields more.
func says(cwd, more string) string {
	if cwd != "" {
		more += `,"cwd":"` + cwd + `"`
	}
	return "{" + more + "}\n"
}

func calls(id string) string {
	return `"type":"assistant","message":{"content":[{"type":"tool_use","id":"` + id + `"}]}`
}

// has is the line with the result of the call id.
func has(id string) string {
	return `"type":"user","message":{"content":[{"tool_use_id":"` + id + `","type":"tool_result"}]}`
}

// ends is a call in the folder from with its result in the folder in.
func ends(id, from, in string) string { return says(from, calls(id)) + says(in, has(id)) }

func resultIn(name string) string {
	return `"type":"user","message":{"content":[{"type":"tool_result","content":"saved to: /p/tool-results/` + name + `\n\nPreview"}]}`
}

func backups(name string) string {
	return `"type":"file-history-snapshot","snapshot":{"trackedFileBackups":{"/f":{"backupFileName":"` + name + `"}}}`
}

func TestABlobGoesByTheLineThatNamesIt(t *testing.T) {
	b := newBlobRun(t)
	sub := filepath.Join(b.sessionDir, "subagents", "agent-a1")
	write(t, b.transcript, ends("toolu_a1", "/own", "/own")+
		ends("toolu_b1", "/b", "/b")+ends("toolu_ab", "/own", "/b")+ends("toolu_ba", "/b", "/own")+says("/b", resultIn("res_b.txt"))+says("", backups(backupOfB))+
		says("/own", resultIn("res_b.txt"))+says("/own", calls("toolu_b1"))+says("/own", has("toolu_b1"))+says("", backups(backupOfB))+says("", backups(backupOfA))+
		ends("toolu_b2", "/b", "/b"))
	write(t, sub+".jsonl", says("", `"type":"fork-context-ref"`)+ends("toolu_s1", "/b", "/b")+ends("toolu_s2", "/own", "/own"))
	write(t, sub+".meta.json", "{}")
	for _, name := range []string{"toolu_a1.txt", "toolu_b1.txt", "toolu_ab.txt", "toolu_ba.txt", "res_b.txt", "toolu_s1.json", "toolu_s2.txt", "image-1.png"} {
		b.result(name)
	}
	b.history(backupOfB)
	b.history(backupOfA)
	b.want("all at once", "own toolu_a1.txt", "/b toolu_b1.txt", " toolu_ab.txt", " toolu_ba.txt", "/b res_b.txt", "/b toolu_s1.json", "own toolu_s2.txt", " image-1.png",
		"/b "+backupOfB, "own "+backupOfA, "/b agent-a1.meta.json")

	// The line can be stored long before the file is there.
	appendTo(t, b.transcript, says("/own", `"uuid":"later"`))
	b.result("toolu_b2.txt")
	b.want("an older line", "/b toolu_b2.txt")
	b.want("nothing new")
}

func TestABlobThatNoLineNames(t *testing.T) {
	b := newBlobRun(t)
	step := func(where, lines, want string) {
		t.Helper()
		appendTo(t, b.transcript, lines)
		name := strings.ReplaceAll(where, " ", "-") + ".png"
		b.result(name)
		b.want(where, want+" "+name)
	}
	write(t, b.transcript, "")
	step("no line yet", "", "own")
	step("a session that stays", in("", "a", 1)+in("/own", "b", 2), "own")
	step("no new line", "", "own")
	step("a move", in("/b", "c", 1), "")
	step("begun elsewhere", in("/own", "d", 1), "")
	step("back again", in("/own", "e", 1), "")
}

// An older clued leaves out of the state that the session moved. Then only what a run sees
// of it says so.
func TestABlobThatNoLineNamesAfterAnOlderVersion(t *testing.T) {
	b := newBlobRun(t)
	sub := filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl")
	write(t, b.transcript, says("/b", calls("toolu_b1"))+says("/own", `"uuid":"x"`))
	write(t, sub, says("/b", `"uuid":"y"`))
	forget := func() {
		t.Helper()
		st := b.state()
		if !st.Moved {
			t.Error("the state does not say that the session moved")
		}
		st.Moved = false
		if err := saveState(filepath.Join(b.stateDir, b.sid+".json"), st); err != nil {
			t.Fatal(err)
		}
	}
	b.want("the lines")
	forget()
	b.result("one.png")
	b.want("a subagent elsewhere", " one.png")
	forget()
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(sub, old, old); err != nil {
		t.Fatal(err)
	}
	b.want("its time is read")
	b.result("two.png")
	b.result("toolu_b1.txt")
	b.want("that one is long done", "own two.png")
}

// The hook of a call can run before the line with the result is there, and the command can
// have changed the folder.
func TestABlobOfACallWaitsForTheResult(t *testing.T) {
	b := newBlobRun(t)
	write(t, b.transcript, says("/own", calls("toolu_a1")))
	b.result("toolu_a1.txt")
	b.want("a session that stays")
	appendTo(t, b.transcript, says("/own", has("toolu_a1")))
	b.want("its result", "own toolu_a1.txt")
	appendTo(t, b.transcript, says("/b", calls("toolu_b1"))+says("/b", calls("toolu_b2"))+says("/own", calls("toolu_a2")))
	for _, name := range []string{"toolu_a2.txt", "toolu_b1.txt", "toolu_b2.txt"} {
		b.result(name)
	}
	b.want("no result")
	appendTo(t, b.transcript, says("/own", has("toolu_a2"))+says("/b", has("toolu_b1"))+strings.TrimSuffix(says("/own", has("toolu_b2")), "\n"))
	b.want("the results", "own toolu_a2.txt", "/b toolu_b1.txt")
	appendTo(t, b.transcript, "\n")
	b.want("and the last", " toolu_b2.txt")
	write(t, filepath.Join(b.sessionDir, "subagents", "agent-a1.meta.json"), "{}")
	appendTo(t, b.transcript, says("/b", `"uuid":"x"`))
	b.want("a subagent without a line")
	write(t, filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl"), says("/b", `"uuid":"y"`))
	b.want("its first line", "/b agent-a1.meta.json")
}

// A hook can run between a file and the line that names it. Until then nothing says that the
// session does not move with that line.
func TestAFileWaitsForItsLine(t *testing.T) {
	meta := filepath.Join("subagents", "agent-a1.meta.json")
	for where, before := range map[string]string{
		"a session that stays": says("/own", `"uuid":"x"`),
		"one that moved":       says("/b", `"uuid":"x"`) + says("/own", `"uuid":"y"`),
	} {
		t.Run(where, func(t *testing.T) {
			b := newBlobRun(t)
			write(t, b.transcript, before+says("/own", calls("toolu_ab")))
			files := func(age time.Duration) {
				for _, name := range []string{"toolu_ab.txt", "toolu_b.txt", "res_a.txt", "res_b.txt"} {
					b.resultOf(name, age)
				}
				b.file(filepath.Join(b.fhRoot, b.sid, backupOfA), age)
				b.file(filepath.Join(b.sessionDir, meta), age)
			}
			files(0)
			b.want("just written")
			files(20 * time.Second)
			b.want("a little later")
			appendTo(t, b.transcript, says("/own", resultIn("res_a.txt"))+says("", backups(backupOfA))+
				says("/b", has("toolu_ab"))+ends("toolu_b", "/b", "/b")+says("/b", resultIn("res_b.txt")))
			write(t, filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl"), says("/b", `"uuid":"z"`))
			b.want("the lines", " toolu_ab.txt", "/b toolu_b.txt", "own res_a.txt", "/b res_b.txt", "own "+backupOfA, "/b agent-a1.meta.json")
		})
	}
	t.Run("no line comes", func(t *testing.T) {
		for where, tc := range map[string]struct{ lines, want string }{
			"a session that stays": {says("/own", `"uuid":"x"`), "own"},
			"one that moved":       {says("/b", `"uuid":"x"`) + says("/own", `"uuid":"y"`), ""},
		} {
			b := newBlobRun(t)
			write(t, b.transcript, tc.lines)
			b.result("toolu_a.txt")
			b.result("res.txt")
			b.file(filepath.Join(b.sessionDir, meta), time.Minute)
			b.want(where+", a minute later", tc.want+" res.txt", tc.want+" agent-a1.meta.json")
			b.resultOf("toolu_a.txt", 9*time.Minute)
			b.want(where + ", nine minutes later")
			b.resultOf("toolu_a.txt", 11*time.Minute)
			b.want(where+", eleven minutes later", tc.want+" toolu_a.txt")
		}
	})
}

// Two transcripts can name one file, and nothing says which of them wrote it.
func TestABlobThatLinesOfTwoFoldersName(t *testing.T) {
	b := newBlobRun(t)
	write(t, b.transcript, says("/own", resultIn("res.txt")))
	write(t, filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl"), says("/b", resultIn("res.txt")))
	b.result("res.txt")
	b.want("both", " res.txt")
}

func TestABlobWaitsWithItsLine(t *testing.T) {
	b := newBlobRun(t)
	b.untold["/b"] = errors.New("not told")
	write(t, b.transcript, ends("toolu_a1", "/own", "/own"))
	sub := filepath.Join(b.sessionDir, "subagents", "agent-")
	write(t, sub+"a1.jsonl", ends("toolu_a2", "/own", "/own")+ends("toolu_b1", "/b", "/b")+ends("toolu_a3", "/own", "/own"))
	write(t, sub+"a1.meta.json", "{}")
	write(t, sub+"a2.jsonl", ends("toolu_b2", "/b", "/b"))
	write(t, sub+"a2.meta.json", "{}")
	for _, name := range []string{"toolu_a1.txt", "toolu_a2.txt", "toolu_a3.txt", "toolu_b1.txt", "toolu_b2.txt"} {
		b.result(name)
	}
	first := []string{"own agent-a1.meta.json", "own toolu_a1.txt", "own toolu_a2.txt"}
	for _, want := range [][]string{first, nil} {
		got, err := b.run()
		if !slices.Equal(got, want) || err == nil || strings.Contains(err.Error(), "/b") || strings.Contains(err.Error(), "toolu_") {
			t.Errorf("blobs = %q, %v; want %q, and no word on those that wait with their lines", got, err, want)
		}
	}
	delete(b.untold, "/b")
	b.want("once it is told", "/b agent-a2.meta.json", "/b toolu_b1.txt", "/b toolu_b2.txt", "own toolu_a3.txt")

	// A line that is stored, in a folder that cannot be told any more.
	appendTo(t, b.transcript, ends("toolu_b3", "/b", "/b"))
	b.want("the line")
	b.untold["/b"] = errors.New("not told")
	appendTo(t, b.transcript, says("/own", `"uuid":"x"`))
	b.result("toolu_b3.txt")
	if got, err := b.run(); len(got) != 0 || err == nil || !strings.Contains(err.Error(), "waits, one of 1 files: not told") {
		t.Errorf("blobs = %q, %v; want it to wait", got, err)
	}
}

// Without a folder in any line nothing else would ask.
func TestNothingMoreGoesOutOnceTheCallIsOver(t *testing.T) {
	b := newBlobRun(t)
	b.over = errors.New("over")
	write(t, b.transcript, in("", "a", 2))
	b.result("image-1.png")
	if got, err := b.run(); err == nil || len(got) != 0 || len(storedLines(t, b.store, b.sid)) != 0 {
		t.Errorf("blobs = %q, %v; want nothing sent", got, err)
	}
	b.over = nil
	b.want("the next call", "own image-1.png")
}

// The folder of a relocated line is that of the session from there on.
func TestARelocatedLineNamesItsFolder(t *testing.T) {
	f := newFixture(t)
	st := newStore()
	own, by, written := perFolder(st, nil)
	run := func(want ...string) {
		t.Helper()
		if _, err := Run(context.Background(), own, by(f.paths()), f.stateDir); err != nil {
			t.Fatal(err)
		}
		if got := written(); !slices.Equal(got, want) {
			t.Errorf("written = %q, want %q", got, want)
		}
	}
	write(t, f.transcript, in("/a", "a", 1)+`{"type":"relocated","relocatedCwd":"/b"}`+"\n"+in("", "b", 1))
	run("/a lines", "/b lines")
	appendTo(t, f.transcript, in("", "c", 1)+`{"type":"other","relocatedCwd":"/c"}`+"\n")
	run("/b lines")
}

func TestABlobWaitsForWhatIsNotKnownYet(t *testing.T) {
	t.Run("a call elsewhere without a result", func(t *testing.T) {
		b := newBlobRun(t)
		write(t, b.transcript, says("/b", calls("toolu_b1"))+says("/own", `"uuid":"x"`))
		b.want("the lines")
		b.result("toolu_b1.txt")
		b.want("a run that stays")
	})
	t.Run("a line that is not complete", func(t *testing.T) {
		b := newBlobRun(t)
		write(t, b.transcript, says("/own", `"uuid":"x"`)+strings.TrimSuffix(says("/b", resultIn("res.txt")), "\n"))
		b.result("res.txt")
		b.want("half a line")
		appendTo(t, b.transcript, "\n")
		b.want("all of it", "/b res.txt")
	})
	t.Run("a folder that cannot be listed", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("the folder can be read whatever its mode")
		}
		b := newBlobRun(t)
		dir := filepath.Join(b.sessionDir, "subagents")
		write(t, filepath.Join(dir, "agent-a1.jsonl"), says("/b", resultIn("res.txt")))
		write(t, b.transcript, says("/own", `"uuid":"x"`))
		b.result("res.txt")
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		if got, err := b.run(); len(got) != 0 || err == nil {
			t.Errorf("blobs = %q, %v; want it to wait, and a word on it", got, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		b.want("listed again", "/b res.txt")
	})
}

// The id of a call is also in lines that do not have its result.
func TestTheResultOfACallIsInALineOfTheUser(t *testing.T) {
	b := newBlobRun(t)
	write(t, b.transcript, says("/own", calls("toolu_a1"))+says("/b", `"type":"data-flow-records","records":[{"tool_use_id":"toolu_a1"}]`)+says("/own", has("toolu_a1")))
	b.result("toolu_a1.txt")
	b.want("its result", "own toolu_a1.txt")
}

func TestASubagentThatWasElsewhereInThisRun(t *testing.T) {
	b := newBlobRun(t)
	write(t, b.transcript, says("/own", `"uuid":"x"`))
	write(t, filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl"), says("/own", `"uuid":"y"`)+says("/b", `"uuid":"z"`)+says("/own", `"uuid":"w"`))
	b.result("image-1.png")
	b.want("back again", " image-1.png")
}

// Which folder a file is of cannot be told by the lines that are new when it is sent.
func TestASessionThatMovedOnceHasMoved(t *testing.T) {
	late := func(t *testing.T, before func(b *blobRun)) {
		b := newBlobRun(t)
		b.result("image-1.png")
		b.fails = true
		before(b)
		b.fails, b.at = false, "/own"
		appendTo(t, b.transcript, says("/own", `"uuid":"last"`))
		b.want("the lines of one folder", " image-1.png")
		if !b.state().Moved {
			t.Error("the state does not say that the session moved")
		}
	}
	run := func(b *blobRun, at, lines string) {
		b.at = at
		appendTo(b.t, b.transcript, lines)
		if _, err := b.run(); err == nil {
			b.t.Error("the blob is sent")
		}
	}
	line := func(cwd string) string { return says(cwd, `"uuid":"x"`) }
	t.Run("one call in each", func(t *testing.T) {
		late(t, func(b *blobRun) { run(b, "/b", line("/b")) })
	})
	t.Run("and another one", func(t *testing.T) {
		late(t, func(b *blobRun) { run(b, "/b", line("/b")); run(b, "/own", line("/own")) })
	})
	t.Run("in one call", func(t *testing.T) {
		late(t, func(b *blobRun) { run(b, "/own", line("/b")+line("/own")) })
	})
	t.Run("a subagent", func(t *testing.T) {
		late(t, func(b *blobRun) {
			sub := filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl")
			write(t, sub, line("/b")+line("/own"))
			run(b, "/own", line("/own"))
			old := time.Now().Add(-2 * time.Hour)
			if err := os.Chtimes(sub, old, old); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("a subagent while the session stands still", func(t *testing.T) {
		late(t, func(b *blobRun) {
			run(b, "/own", line("/own"))
			sub := filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl")
			write(t, sub, line("/b"))
			old := time.Now().Add(-2 * time.Hour)
			if err := os.Chtimes(sub, old, old); err != nil {
				t.Fatal(err)
			}
			run(b, "/b", "")
			run(b, "/own", line("/own"))
		})
	})
	t.Run("a run that stops", func(t *testing.T) {
		late(t, func(b *blobRun) {
			b.untold["/c"] = errors.New("not told")
			run(b, "/b", line("/own")+line("/b")+line("/c"))
			if !b.state().Moved {
				t.Error("what was stored is forgotten")
			}
			delete(b.untold, "/c")
			run(b, "/c", "")
		})
	})
	t.Run("a session that stays", func(t *testing.T) {
		b := newBlobRun(t)
		for range 3 {
			appendTo(t, b.transcript, line("/own"))
			b.want("no blob")
		}
		if b.result("image-1.png"); b.state().Moved {
			t.Error("the state says that the session moved")
		}
		b.want("the blob", "own image-1.png")
	})
}

func TestABlobThatNoLineNamesWaitsForLinesThatWait(t *testing.T) {
	b := newBlobRun(t)
	b.untold["/b"] = errors.New("not told")
	write(t, b.transcript, says("/own", `"uuid":"x"`))
	write(t, filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl"), says("/own", `"uuid":"y"`)+says("/b", `"uuid":"z"`))
	b.result("image-1.png")
	for range 2 {
		if got, err := b.run(); len(got) != 0 || err == nil {
			t.Errorf("blobs = %q, %v; want none", got, err)
		}
	}
	delete(b.untold, "/b")
	b.want("once it is told", " image-1.png")
}

// A call that was broken off has no result, and its file is not looked for for good.
func TestAResultIsNotWaitedForForever(t *testing.T) {
	b := newBlobRun(t)
	write(t, b.transcript, says("/own", calls("toolu_a1"))+says("/b", calls("toolu_b1")))
	b.result("toolu_a1.txt")
	b.result("toolu_b1.txt")
	b.want("at first")
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"toolu_a1.txt", "toolu_b1.txt"} {
		if err := os.Chtimes(filepath.Join(b.sessionDir, "tool-results", name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	b.want("an hour later", " toolu_a1.txt", " toolu_b1.txt")
}

// The lines are stored, so no later run looks at the folder before them again.
func TestAMoveThatCannotBeToldIsOne(t *testing.T) {
	line := func(cwd string) string { return says(cwd, `"uuid":"x"`) }
	late := func(t *testing.T, prepare func(b *blobRun, sub string) (file string)) {
		b := newBlobRun(t)
		sub := filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl")
		b.fails = true
		b.result("image-1.png")
		file := prepare(b, sub)
		b.at, b.untold["/b"] = "/own", errors.New("not told")
		appendTo(t, file, line("/own"))
		if got, err := b.run(); !slices.Equal(got, []string{" image-1.png"}) || err == nil { // tried, and the server is away
			t.Errorf("blobs = %q, %v; want it by the strictest settings", got, err)
		}
		if !b.state().Moved {
			t.Error("the state does not say that the session moved")
		}
		delete(b.untold, "/b")
		b.fails = false
		appendTo(t, file, line("/own"))
		b.want("once it is told", " image-1.png")
	}
	t.Run("in the session", func(t *testing.T) {
		late(t, func(b *blobRun, _ string) string {
			b.at = "/b"
			write(t, b.transcript, line("/b"))
			_, _ = b.run()
			return b.transcript
		})
	})
	t.Run("in a subagent", func(t *testing.T) {
		late(t, func(b *blobRun, sub string) string {
			write(t, b.transcript, line("/own"))
			write(t, sub, line("/b"))
			_, _ = b.run()
			st := b.state()
			st.Moved = false // as an older version leaves it
			if err := saveState(filepath.Join(b.stateDir, b.sid+".json"), st); err != nil {
				t.Fatal(err)
			}
			return sub
		})
	})
}

// No later hook of the session sends what waited.
func TestAtTheEndOfASessionItsFilesWaitNoMore(t *testing.T) {
	const stays, moved = `"uuid":"x"`, "a session that moved"
	before := map[string]string{"a session that stays": says("/own", stays), moved: says("/b", stays) + says("/own", stays)}
	for where, lines := range before {
		t.Run(where, func(t *testing.T) {
			b := newBlobRun(t)
			write(t, b.transcript, lines+says("/own", calls("toolu_own"))+ends("toolu_done", "/own", "/own"))
			for _, name := range []string{"image-1.png", "toolu_none.txt", "toolu_own.txt"} {
				b.resultOf(name, 0)
			}
			b.file(filepath.Join(b.sessionDir, "subagents", "agent-a1.meta.json"), 0)
			b.want("in the middle")
			b.resultOf("toolu_done.txt", 0)
			b.last = true
			to := map[bool]string{true: "", false: "own"}[where == moved]
			b.want("at the end", to+" image-1.png", to+" toolu_none.txt", to+" toolu_own.txt", to+" agent-a1.meta.json", "own toolu_done.txt")
			b.want("once more")
		})
	}
	t.Run("a call elsewhere that was broken off", func(t *testing.T) {
		b := newBlobRun(t)
		b.last = true
		write(t, b.transcript, says("/b", calls("toolu_b"))+says("/own", stays))
		b.resultOf("toolu_b.txt", 0)
		b.want("at the end", " toolu_b.txt")
	})
	t.Run("a line that is not stored", func(t *testing.T) {
		b := newBlobRun(t)
		b.last = true
		write(t, b.transcript, says("/own", stays)+strings.TrimSuffix(says("/b", resultIn("res.txt")), "\n"))
		b.resultOf("res.txt", 0)
		b.want("the file waits with its line")
	})
	t.Run("lines that wait", func(t *testing.T) {
		b := newBlobRun(t)
		b.last, b.untold["/b"] = true, errors.New("not told")
		write(t, b.transcript, says("/own", stays))
		write(t, filepath.Join(b.sessionDir, "subagents", "agent-a1.jsonl"), says("/b", resultIn("res.txt")))
		b.resultOf("res.txt", 0)
		b.resultOf("image-1.png", 0)
		if got, err := b.run(); !slices.Equal(got, []string{" image-1.png"}) || err == nil {
			t.Errorf("blobs = %q, %v; want the one that no line names by the strictest settings", got, err)
		}
	})
	t.Run("a folder that cannot be listed", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("the folder can be read whatever its mode")
		}
		b := newBlobRun(t)
		b.last = true
		dir := filepath.Join(b.sessionDir, "subagents")
		write(t, filepath.Join(dir, "agent-a1.jsonl"), says("/own", stays))
		write(t, b.transcript, says("/own", stays))
		b.resultOf("image-1.png", 0)
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		if got, _ := b.run(); !slices.Equal(got, []string{" image-1.png"}) {
			t.Errorf("blobs = %q, want it by the strictest settings", got)
		}
	})
	t.Run("another run has the lock", func(t *testing.T) {
		b := newBlobRun(t)
		b.last = true
		write(t, b.transcript, says("/own", stays))
		b.resultOf("image-1.png", 0)
		if err := os.MkdirAll(b.stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		lock, held, err := statefile.Acquire(filepath.Join(b.stateDir, b.sid+".lock"))
		if held || err != nil {
			t.Fatal(held, err)
		}
		time.AfterFunc(200*time.Millisecond, lock.Release)
		b.want("the end waits for it", "own image-1.png")
	})
}

// The next hook goes on where this one stopped, and what it cannot use of that is no harm.
func TestTheLookForLinesIsKeptInTheState(t *testing.T) {
	b := newBlobRun(t)
	path := filepath.Join(b.stateDir, b.sid+".json")
	write(t, b.transcript, ends("toolu_a", "/own", "/b")+says("/b", resultIn("b.txt")))
	b.result("none.txt")
	b.want("the first run", " none.txt")
	info, err := os.Stat(b.transcript)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := loadState(path); err != nil || st.Names == nil || st.Names.Read[""].To != info.Size() || st.Names.Found["b.txt"] == nil {
		t.Errorf("state = %+v, %v; want the transcript read to %d and the name of a file to come", st.Names, err, info.Size())
	}
	b.result("b.txt")
	b.want("a file that came after its line", "/b b.txt")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	state["names"] = json.RawMessage(`"of another version"`)
	if raw, err = json.Marshal(state); err != nil {
		t.Fatal(err)
	}
	write(t, path, string(raw))
	b.resultOf("toolu_a.txt", 0)
	b.want("names that cannot be read", " toolu_a.txt")
}
