package redact_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// linked is a folder real with client-a in it, and a symlink link to it.
func linked(t *testing.T) (real, link string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	real, link = filepath.Join(base, "real"), filepath.Join(base, "link")
	must(t, os.MkdirAll(filepath.Join(real, "client-a"), 0o700))
	must(t, os.Symlink(real, link))
	return real, link
}

func excluding(t *testing.T, folders []string, opts ...redact.Option) (st, inner session.Store) {
	t.Helper()
	inner = memsession.New()
	st, err := redact.FromConfig(inner, session.Config{ExcludePaths: folders}, opts...)
	must(t, err)
	return st, inner
}

// folderWriters write something of the session s1 that names a folder.
var folderWriters = map[string]func(st session.Store, cwd string) error{
	"event": func(st session.Store, cwd string) error {
		return st.InsertHookEvent(context.Background(), session.Doc{"session_id": "s1", "account_id": account, "cwd": cwd})
	},
	"line": func(st session.Store, cwd string) error {
		return st.UpsertTranscriptLines(context.Background(), []session.TranscriptLine{{SessionID: "s1", AccountID: account, Line: map[string]any{"cwd": cwd}}})
	},
	"subagent line": func(st session.Store, cwd string) error {
		return st.UpsertSubagentLine(context.Background(), session.SubagentLine{SessionID: "s1", SubagentID: "a", AccountID: account, Line: map[string]any{"cwd": cwd}})
	},
	"subagent lines": func(st session.Store, cwd string) error {
		return st.UpsertSubagentLines(context.Background(), []session.SubagentLine{{SessionID: "s1", SubagentID: "a", AccountID: account, Line: map[string]any{"cwd": cwd}}})
	},
	"record": func(st session.Store, cwd string) error {
		return st.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: account, Cwd: cwd, LastSeen: time.Now()})
	},
}

// holds is how much the store has of the session s1.
func holds(t *testing.T, st session.Store) int {
	t.Helper()
	n := countLines(t, st)
	for _, collection := range []string{"hook_events", "blobs"} {
		docs, err := st.Unenriched(context.Background(), collection, "none", 0)
		must(t, err)
		n += len(docs)
	}
	if _, err := st.GetSession(context.Background(), account, "s1"); err == nil {
		n++
	}
	return n
}

// A symlink between the pattern and the folder does not matter on the machine that
// has both. A server goes by the names, and asks its file system nothing.
func TestAFolderIsExcludedThroughSymlinks(t *testing.T) {
	real, link := linked(t)
	for name, c := range map[string]struct{ pattern, cwd string }{
		"the pattern by the link, the folder by the real path": {link + "/client-*", real + "/client-a/sub"},
		"the pattern by the real path, the folder by the link": {real + "/client-*", link + "/client-a"},
	} {
		for what, write := range folderWriters {
			t.Run(name+", "+what, func(t *testing.T) {
				blob := session.Blob{SessionID: "s1", AccountID: account, BlobType: "tool-result", Name: "x", Content: "text", Encoding: "utf8"}
				st, inner := excluding(t, []string{c.pattern}, redact.LocalFolders())
				must(t, write(st, c.cwd))
				must(t, st.UpsertBlob(context.Background(), blob))
				if n := holds(t, inner); n != 0 {
					t.Errorf("%d documents are stored", n)
				}
				must(t, write(st, real+"/other"))
				st, inner = excluding(t, []string{c.pattern}, redact.LocalFolders())
				must(t, write(st, real+"/other"))
				must(t, st.UpsertBlob(context.Background(), blob))
				if n := holds(t, inner); n != 2 {
					t.Errorf("of a session in another folder %d documents are stored, want 2", n)
				}

				defer realpath.Replace(func(dir string) (string, error) {
					t.Errorf("a server asks its file system for %s", dir)
					return dir, nil
				})()
				st, inner = excluding(t, []string{c.pattern})
				must(t, write(st, c.cwd))
				if n := holds(t, inner); n != 1 {
					t.Errorf("a server stores %d documents, want 1", n)
				}
			})
		}
	}
}

// What the capture of Codex asks, what the gates ask and what the store does have
// one answer.
func TestTheRulesForAFolderAgree(t *testing.T) {
	real, link := linked(t)
	must(t, os.Symlink(filepath.Join(real, "client-a"), filepath.Join(filepath.Dir(real), "out")))
	for _, c := range []struct {
		pattern, cwd string
		want         bool
	}{
		{link + "/client-*", real + "/client-a", true},
		{real + "/client-*", link + "/client-a", true},
		{real + "/client-*", link + "/client-gone/sub", true},               // the folder is gone
		{link + "/gone/*", real + "/gone/x", true},                          // so is that of the pattern
		{real + "/client-*", link + "/other", false},                        //
		{real + "/client-b", filepath.Dir(real) + "/out/../client-b", true}, // the system's ".."
		{filepath.Dir(real) + "/client-b", filepath.Dir(real) + "/out/../client-b", true},
		{real + "/client-*", "file://" + link + "/client-a", true},
		{link + "/client-*", "file://" + real + "/client-a", true},
		{real + "/client-*", "file:nowhere", true}, // cannot be decoded
		{real + "/client-*", "link/client-a", false},
		{real + "/client-*", `C:\link\client-a`, false},
		{"C:/work/*", "file:///C:/work/x", true},
		{"*", "", false},
		// Only the part of a pattern before its first sign of a glob is followed.
		{filepath.Dir(real) + "/ou*", real + "/client-a", false},
	} {
		st, inner := excluding(t, []string{c.pattern}, redact.OnePerson(), redact.LocalFolders())
		rule := redact.Excluding(st)
		judged, err := rule.JudgeFolder(context.Background(), c.cwd)
		must(t, err)
		must(t, folderWriters["event"](st, c.cwd))
		stored := holds(t, inner) == 1
		if codexs := covers(t, c.pattern)(c.cwd); codexs != c.want || judged != c.want || rule.FolderExcluded(c.cwd) != c.want || stored == c.want {
			t.Errorf("%s in %s: FolderRule %v, JudgeFolder %v, stored %v; want excluded: %v", c.cwd, c.pattern, codexs, judged, stored, c.want)
		}
	}
}

// covers is the rule for folders that can be told.
func covers(t *testing.T, patterns ...string) func(folder string) bool {
	rule := redact.FolderRule(patterns)
	return func(folder string) bool {
		t.Helper()
		excluded, err := rule.Judge(context.Background(), folder)
		must(t, err)
		return excluded
	}
}

// A link that is made or changed counts once the last answer is old. A folder that
// a pattern led to stays excluded in this process.
func TestALinkThatChanges(t *testing.T) {
	real, link := linked(t)
	next := filepath.Join(filepath.Dir(real), "next")
	must(t, os.MkdirAll(filepath.Join(next, "client-a"), 0o700))
	covered := covers(t, link+"/client-*")
	if !covered(real+"/client-a") || covered(next+"/client-a") {
		t.Fatal("the link is not followed")
	}
	must(t, os.Remove(link))
	must(t, os.Symlink(next, link))
	time.Sleep(realpath.KeptFor + 50*time.Millisecond)
	if !covered(next + "/client-a") {
		t.Error("the new folder of the link is not covered")
	}
	if !covered(real + "/client-a") {
		t.Error("the first folder of the link is let in")
	}
}

// The file system is asked once in a while, not for each line.
func TestLinesAskTheFileSystemSeldom(t *testing.T) {
	real, link := linked(t)
	var asked atomic.Int32
	defer realpath.Replace(func(dir string) (string, error) {
		asked.Add(1)
		return filepath.EvalSymlinks(dir)
	})()
	st, _ := excluding(t, []string{link + "/client-*"}, redact.LocalFolders())
	began := time.Now()
	for range 2000 {
		must(t, folderWriters["line"](st, real+"/other/deep"))
	}
	// Each time the pattern, the folder, and its two parents that are there or not.
	if n, most := asked.Load(), 4*int32(time.Since(began)/realpath.KeptFor+1); n > most {
		t.Errorf("asked %d times, want at most %d", n, most)
	}
}

// away is a file system that does not answer for what is below dir until back is
// called.
func away(t *testing.T, dir string) (back func()) {
	t.Helper()
	gone := make(chan struct{})
	restore := realpath.Replace(func(name string) (string, error) {
		if strings.HasPrefix(name, dir) {
			<-gone
		}
		return filepath.EvalSymlinks(name)
	})
	var once atomic.Bool
	back = func() {
		if once.CompareAndSwap(false, true) {
			close(gone)
		}
	}
	t.Cleanup(func() { back(); restore() })
	return back
}

// Nothing of a folder is stored, and nobody is excluded for it, while its file
// system does not answer.
func TestAFolderThatCannotBeTold(t *testing.T) {
	real, link := linked(t)
	back := away(t, link)
	st, inner := excluding(t, []string{real + "/client-*"}, redact.LocalFolders())
	for what, write := range folderWriters {
		if what == "line" || what == "record" {
			continue // these wait for their context
		}
		if err := write(st, link+"/other"); !errors.Is(err, redact.ErrFolderUntold) {
			t.Errorf("%s: %v", what, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Line: map[string]any{"cwd": link + "/other"}}}); !errors.Is(err, redact.ErrFolderUntold) {
		t.Errorf("line: %v", err)
	}
	rule := redact.Excluding(st)
	if rule.FolderExcluded(link + "/client-a") {
		t.Error("a folder that cannot be told counts as excluded")
	}
	if excluded, err := redact.FolderRule([]string{real + "/client-*"}).Judge(context.Background(), link+"/client-a"); excluded || !errors.Is(err, redact.ErrFolderUntold) {
		t.Errorf("FolderRule: %v, %v", excluded, err)
	}
	if !rule.FolderExcluded(real+"/client-a") || rule.SessionExcluded(account, "s1") || holds(t, inner) != 0 {
		t.Error("the other answers depend on it")
	}

	stored := make(chan error)
	go func() { stored <- folderWriters["line"](st, link+"/other") }()
	time.Sleep(20 * time.Millisecond)
	back()
	must(t, <-stored)
	if n := countLines(t, inner); n != 1 {
		t.Errorf("%d lines are stored after the answer", n)
	}
}

// A pattern on a share that is away counts by its name, and holds up one call.
func TestAPatternThatCannotBeTold(t *testing.T) {
	real, link := linked(t)
	back := away(t, link)
	covered := covers(t, link+"/client-*")
	if covered(real+"/client-a") || !covered(link+"/client-a") {
		t.Error("the pattern does not count by its name")
	}
	began := time.Now()
	for range 100 {
		covered(real + "/client-a")
	}
	if took := time.Since(began); took > realpath.Limit {
		t.Errorf("a hundred more calls took %v", took)
	}
	back()
	time.Sleep(realpath.KeptFor + 50*time.Millisecond)
	if !covered(real + "/client-a") {
		t.Error("the pattern is not followed once its file system answers")
	}
}

// The last answer goes on while a file system that gave one is away.
func TestAKnownFolderWhoseFileSystemGoesAway(t *testing.T) {
	real, link := linked(t)
	st, inner := excluding(t, []string{real + "/client-*"}, redact.LocalFolders())
	must(t, folderWriters["event"](st, link+"/other"))
	away(t, link)
	time.Sleep(realpath.KeptFor + 50*time.Millisecond)
	must(t, folderWriters["event"](st, link+"/other"))
	if n := holds(t, inner); n != 2 {
		t.Errorf("%d events are stored, want 2", n)
	}
}

// An event of Codex names the folder of its command too.
func TestEventTold(t *testing.T) {
	real, link := linked(t)
	away(t, link)
	st, _ := excluding(t, []string{real}, redact.LocalFolders())
	event := session.Doc{"cwd": "/work", "tool_name": "exec_command", "tool_input": map[string]any{"cmd": "ls", "workdir": link}}
	rule := redact.Excluding(st)
	must(t, rule.EventTold(context.Background(), event))
	event["clued_agent"] = session.AgentCodex
	if err := rule.EventTold(context.Background(), event); !errors.Is(err, redact.ErrFolderUntold) {
		t.Errorf("err = %v", err)
	}
}

// The places of the patterns that do not resolve are those in excludePaths, bad ones
// counted.
func TestThePlacesOfUnresolvedPatterns(t *testing.T) {
	real, link := linked(t)
	back := away(t, link)
	rule := redact.FolderRule([]string{"[", link + "/a", real, link + "/b"})
	before := rule.Now()
	if before != "1 3" || !rule.Holds(before) || !rule.Holds("") || rule.Holds("2") {
		t.Errorf("Now = %q", before)
	}
	back()
	time.Sleep(realpath.KeptFor + 50*time.Millisecond)
	if now := rule.Now(); now != "" || rule.Holds(before) || !rule.Holds("") {
		t.Errorf("after the answer, Now = %q", now)
	}
}

// When the folder of a waiting event turns out to be excluded, many writes at once find
// either that or the mark: none is stored. An event leaves the announced record, a line
// does not.
func TestWritesAtOnceOfASessionThatWasUndecided(t *testing.T) {
	real, link := linked(t)
	back := away(t, link)
	const sessions, writers = 200, 8
	inside, at := link+"/client-a", time.Now()
	st, inner := excluding(t, []string{real + "/client-*"}, redact.LocalFolders())
	rule := redact.Excluding(st)
	id := func(i int) string { return fmt.Sprint("s", i) }
	first := func(i int) session.Session {
		return session.Session{SessionID: id(i), AccountID: account, Cwd: "/work", LastSeen: at}
	}
	for i := range sessions {
		rule.AnnounceSession(first(i))
		if err := rule.EventTold(context.Background(), session.Doc{"session_id": id(i), "account_id": account, "cwd": inside}); !errors.Is(err, redact.ErrFolderUntold) {
			t.Fatal(err)
		}
	}
	back()
	realpath.Of(context.Background(), inside, true)
	for i := range sessions {
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range writers {
			wg.Go(func() {
				<-start
				if i%2 == 0 {
					must(t, st.InsertHookEvent(context.Background(), session.Doc{"session_id": id(i), "account_id": account, "cwd": "/work"}))
				} else {
					must(t, st.UpsertTranscriptLines(context.Background(), []session.TranscriptLine{{SessionID: id(i), AccountID: account, Line: map[string]any{"cwd": "/work"}}}))
				}
			})
		}
		close(start)
		wg.Wait()
		must(t, st.UpsertSession(context.Background(), first(i)))
		if _, err := inner.GetSession(context.Background(), account, id(i)); (err == nil) != (i%2 == 0) {
			t.Errorf("%s: the announced record: %v", id(i), err)
		}
		if n, err := inner.CountTranscriptLines(context.Background(), account, id(i)); n != 0 || err != nil {
			t.Errorf("%s: %d lines are stored, %v", id(i), n, err)
		}
	}
	if events, err := inner.Unenriched(context.Background(), "hook_events", "none", 0); len(events) != 0 || err != nil {
		t.Errorf("%d events are stored, %v", len(events), err)
	}
}

// A link leads to its target also while that is not there, as a volume that is not
// mounted: a pattern by the link covers what is named by the target, and the other way
// round.
func TestAFolderOnAVolumeThatIsAway(t *testing.T) {
	real, link := linked(t)
	must(t, os.RemoveAll(real))
	for pattern, cwd := range map[string]string{link + "/client-*": real + "/client-a", real + "/client-*": link + "/client-a"} {
		if excluded := covers(t, pattern); !excluded(cwd) || excluded(filepath.Dir(cwd)+"/other") {
			t.Errorf("%s in %s: not as while it is there", cwd, pattern)
		}
		for what, write := range folderWriters {
			st, inner := excluding(t, []string{pattern}, redact.LocalFolders())
			must(t, write(st, cwd))
			if n := holds(t, inner); n != 0 {
				t.Errorf("%s: %d things are stored of %s in %s", what, n, cwd, pattern)
			}
		}
		if rule := redact.FolderRule([]string{pattern}); rule.Now() != "" {
			t.Errorf("%s counts as unresolved", pattern)
		}
	}
}

// The folder that a link leads to is a name, whatever signs of a glob are in it. Only
// what the user wrote is a pattern.
func TestALinkToAFolderWithTheSignsOfAGlob(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	names := map[string][]string{"[24] work": {"2 work", "4 work"}, "[x": {"x"}} // the last is no good glob
	if runtime.GOOS != "windows" {
		names["a*b"], names["a?c"], names[`d\e`] = []string{"ab", "axb"}, []string{"abc"}, []string{"de"}
	}
	i := 0
	for name, siblings := range names {
		i++
		real, link := filepath.Join(base, name), filepath.Join(base, fmt.Sprint("link", i))
		must(t, os.MkdirAll(real, 0o700))
		must(t, os.Symlink(real, link))
		all, some, deep := covers(t, link), covers(t, link+"/client-*"), covers(t, link+"/client-*/src")
		for folder, want := range map[string][3]bool{
			real:                      {true, false, false},
			real + "/client-a":        {true, true, false},
			real + "/client-a/src/x":  {true, true, true},
			real + "/other/client-a":  {true, false, false},
			real + "/other":           {true, false, false},
			real + "2/client-a":       {false, false, false},
			link + "/client-a/src":    {true, true, true},
			link + "/other":           {true, false, false},
			filepath.Dir(real) + "/x": {false, false, false},
		} {
			if got := [3]bool{all(folder), some(folder), deep(folder)}; got != want {
				t.Errorf("%s: %v, want %v", folder, got, want)
			}
		}
		for _, sibling := range siblings {
			if folder := filepath.Join(base, sibling, "client-a"); all(folder) || some(folder) {
				t.Errorf("%s is excluded by a link to %s", folder, real)
			}
		}
	}
	// A written pattern stays a glob.
	written := covers(t, base+"/[24] work")
	if !written(base+"/2 work/x") || written(base+"/3 work/x") {
		t.Error("a written pattern is no glob any more")
	}
}
