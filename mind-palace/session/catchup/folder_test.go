package catchup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// in is n lines that name the folder cwd, and none for "".
func in(cwd, tag string, n int) string {
	var b strings.Builder
	for i := range n {
		if cwd == "" {
			fmt.Fprintf(&b, "{\"uuid\":\"%s%d\"}\n", tag, i)
		} else {
			fmt.Fprintf(&b, "{\"uuid\":\"%s%d\",\"cwd\":%q}\n", tag, i, cwd)
		}
	}
	return b.String()
}

// perFolder has the lines of each folder go to a store of its own over st. What it
// returns gives the writes since the last call, as "<folder>: <uuids>".
func perFolder(st session.Store, untold map[string]error) (own session.Store, p func(Paths) Paths, written func() []string) {
	var notes []string
	note := func(folder, write string) { notes = append(notes, folder+" "+strings.Fields(write)[0]) }
	return &writesOf{st, "own", note}, func(p Paths) Paths {
			p.StoreFor = storeOfEach(st, untold, note)
			return p
		}, func() []string {
			out := notes
			notes = nil
			return slices.DeleteFunc(out, func(s string) bool { return !strings.HasSuffix(s, " lines") })
		}
}

func uuids(docs []session.Doc) string {
	var out []string
	for i, d := range docs {
		if d["seq"] != i {
			out = append(out, fmt.Sprintf("(seq %v)", d["seq"]))
		}
		out = append(out, uuid(d))
	}
	return strings.Join(out, " ")
}

func TestEachLineGoesThroughTheStoreOfItsFolder(t *testing.T) {
	f := newFixture(t)
	st := newStore()
	own, by, written := perFolder(st, nil)
	run := func() {
		t.Helper()
		if _, err := Run(context.Background(), own, by(f.paths()), f.stateDir); err != nil {
			t.Fatal(err)
		}
	}
	check := func(where string, want ...string) {
		t.Helper()
		if got := written(); !slices.Equal(got, want) {
			t.Errorf("%s: written = %q, want %q", where, got, want)
		}
	}
	sub := filepath.Join(f.sessionDir, "subagents", "agent-a1.jsonl")
	write(t, f.transcript, in("", "first", 1)+in("/a", "a", 2)+in("", "none", 1)+in("/b", "b", 1)+in("", "after", 1)+in("/a", "c", 1))
	run()
	check("a transcript", "/a lines", "/b lines", "/a lines")
	if got := uuids(storedLines(t, st, f.sid)); got != "first0 a0 a1 none0 b0 after0 c0" {
		t.Errorf("stored = %q", got)
	}

	// A later run knows the folder before its first line.
	appendTo(t, f.transcript, in("/b", "d", 1)+`{"uuid":"long","text":"`+strings.Repeat("x", 3<<20)+"\"}\n")
	run()
	check("a move", "/b lines")
	appendTo(t, f.transcript, in("", "e", 1))
	run()
	check("a line without a folder", "/b lines")

	write(t, sub, in("", "s", 1)+in("/b", "t", 1))
	run()
	check("a subagent", "/b lines")
	appendTo(t, sub, in("", "u", 1)+in("/a", "v", 1))
	run()
	check("a subagent that goes on", "/b lines", "/a lines")

	// No line names a folder yet, and then one does.
	f.transcript, f.sessionDir, f.sid = strings.Replace(f.transcript, f.sid, "other", 1), strings.Replace(f.sessionDir, f.sid, "other", 1), "other"
	write(t, f.transcript, in("", "x", 2))
	run()
	check("no folder in the file", "own lines")
	appendTo(t, f.transcript, in("", "y", 600)+in("/a", "z", 1))
	run()
	check("the folder is far below", "/a lines", "/a lines")
}

func TestALineWhoseStoreIsNotToldWaitsWithWhatIsAfterIt(t *testing.T) {
	f := newFixture(t)
	st := newStore()
	untold := map[string]error{"/b": errors.New("not told")}
	own, by, _ := perFolder(st, untold)
	run := func() (Report, error) { return Run(context.Background(), own, by(f.paths()), f.stateDir) }
	write(t, f.transcript, in("/a", "a", 2)+in("/b", "b", 1)+in("/a", "c", 1))
	for range 2 {
		rep, err := run()
		if err == nil || !strings.Contains(err.Error(), "not told") || strings.Contains(err.Error(), "/b") {
			t.Errorf("err = %v, want why, without the folder", err)
		}
		if got := uuids(storedLines(t, st, f.sid)); got != "a0 a1" {
			t.Errorf("stored = %q, %+v, want what is before the line", got, rep)
		}
	}
	delete(untold, "/b")
	if _, err := run(); err != nil {
		t.Fatal(err)
	}
	if got := uuids(storedLines(t, st, f.sid)); got != "a0 a1 b0 c0" {
		t.Errorf("stored = %q, want all in the file's order", got)
	}

	untold["/b"] = errors.New("not told")
	write(t, filepath.Join(f.sessionDir, "subagents", "agent-a1.jsonl"), in("/a", "s", 1)+in("/b", "t", 1)+in("/a", "u", 1))
	write(t, filepath.Join(f.sessionDir, "subagents", "agent-a2.jsonl"), in("/a", "v", 1))
	if rep, err := run(); err == nil || rep.Subagents != 2 {
		t.Errorf("subagents: %+v, %v; want the lines before it, and those of the other file", rep, err)
	}
	delete(untold, "/b")
	if rep, err := run(); err != nil || rep.Subagents != 2 {
		t.Errorf("subagents: %+v, %v; want the two that waited", rep, err)
	}
}

// Who stays in one folder, or in several with one store, has the writes of before.
func TestLinesOfOneStoreGoInTheSameBatches(t *testing.T) {
	text := in("/a", "a", 700) + in("/a/sub", "b", 20) + in("/a", "c", 500)
	batches := func(storeFor bool) []int {
		f := newFixture(t)
		st, p := newStore(), f.paths()
		write(t, f.transcript, text)
		if storeFor {
			p.StoreFor = func(context.Context, string) (session.Store, error) { return st, nil }
		}
		if _, err := Run(context.Background(), st, p, f.stateDir); err != nil {
			t.Fatal(err)
		}
		return st.batchSizes
	}
	if with, without := batches(true), batches(false); !slices.Equal(with, without) || len(with) != 3 {
		t.Errorf("batches = %v, want %v", with, without)
	}
}
