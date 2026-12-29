package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// newLinkedFixture is a daemon that excludes a folder, over the store that `daemon
// run` gives it; real is a folder with client-a in it, and link a symlink to it.
func newLinkedFixture(t *testing.T, pattern func(real, link string) string) (f *gateFixture, real, link string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link = filepath.Join(base, "real"), filepath.Join(base, "link")
	if err := os.MkdirAll(filepath.Join(real, "client-a"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	return linkedDaemon(t, linestore.Wrap(memsession.New()), nil, pattern(real, link)), real, link
}

// linkedDaemon is a daemon with the store that `daemon run` gives it. It comes after
// before, over the same transcripts and log, when that is not nil.
func linkedDaemon(t *testing.T, inner session.Store, before *gateFixture, excludePaths ...string) *gateFixture {
	t.Helper()
	st, err := redact.FromConfig(inner, session.Config{ExcludePaths: excludePaths}, redact.OnePerson(), redact.LocalFolders())
	if err != nil {
		t.Fatal(err)
	}
	f := newCodexFixture(t, st, func(o *Options) {
		if before != nil {
			before.d.shutdown()
			o.Config = before.d.opts.Config
		}
		o.Config.ExcludePaths = excludePaths
	})
	if before != nil {
		f.tmp = before.tmp
	}
	return &gateFixture{f, inner}
}

// Nothing of a session is stored whose folder is excluded through a symlink, by an
// event, by a line of its transcript or by one of a subagent.
func TestTheDaemonExcludesThroughSymlinks(t *testing.T) {
	byLink := func(_, link string) string { return link + "/client-*" }
	byReal := func(real, _ string) string { return real + "/client-*" }
	for name, pattern := range map[string]func(real, link string) string{"pattern by the link": byLink, "pattern by the real path": byReal} {
		for _, by := range []string{"event", "line", "subagent"} {
			t.Run(name+", "+by, func(t *testing.T) {
				f, real, link := newLinkedFixture(t, pattern)
				inside := link + "/client-a"
				if name == "pattern by the link" {
					inside = real + "/client-a"
				}
				main, cwd := filepath.Join(f.tmp, "projects", "p", "s1.jsonl"), "/work"
				first := in("/work")
				switch by {
				case "event":
					cwd = inside
				case "line":
					first = in(inside)
				case "subagent":
					writeLines(t, filepath.Join(f.tmp, "projects", "p", "s1", "subagents", "agent-a.jsonl"), in(inside))
				}
				writeLines(t, main, first)
				writeLines(t, filepath.Join(f.tmp, "projects", "p", "s1", "tool-results", "x.txt"), in("/work"))
				f.sendDoc(t, prompt(cwd, main, "one"))
				f.sendDoc(t, prompt("/work", main, "two"))
				f.stores(t)
				if doc := sessionDoc(f.inner, "s1"); doc != nil {
					t.Errorf("record = %v", doc)
				}
				f.d.shutdown()
				if blobs, err := f.inner.Unenriched(context.Background(), "blobs", "none", 0); err != nil || len(blobs) != 0 {
					t.Errorf("blobs = %v, %v", blobs, err)
				}
				if n := len(originals(t, f.inner, "s1", "")) + len(originals(t, f.inner, "s1", "a")); n != 0 || f.inLog(t) != 0 {
					t.Errorf("%d lines are stored, %d events wait", n, f.inLog(t))
				}
				f.forgetLog()
			})
		}
	}
}

// An event waits in the log while the file system of its folder does not answer, and
// holds up no other session. Then it is judged.
func TestAnEventWaitsForTheFileSystemOfItsFolder(t *testing.T) {
	for _, agent := range []string{"", session.AgentCodex} {
		for sub, want := range map[string][]string{"/client-a": {"other"}, "/open": {"other", "one"}} {
			t.Run(agent+sub, func(t *testing.T) {
				f, _, link := newLinkedFixture(t, func(real, _ string) string { return real + "/client-*" })
				gone := make(chan struct{})
				defer realpath.Replace(func(name string) (string, error) {
					if strings.HasPrefix(name, link) {
						<-gone
					}
					return filepath.EvalSymlinks(name)
				})()
				ev := prompt(link+sub, "", "one")
				if agent != "" {
					ev["clued_agent"] = agent
				}
				f.sendDoc(t, ev)
				other := prompt("/work", "", "other")
				other["session_id"] = "s2"
				f.sendDoc(t, other)
				f.stores(t, "other")
				if n := f.inLog(t); n != 1 {
					t.Errorf("%d events wait, want 1", n)
				}
				close(gone)
				realpath.Of(context.Background(), link+sub, true) // the answer is there
				f.d.flushWAL(context.Background())
				f.stores(t, want...)
				if n := f.inLog(t); n != 0 {
					t.Errorf("%d events wait after the answer", n)
				}
				if out := f.logs.String(); !strings.Contains(out, "wait in the write-ahead log") || strings.Contains(out, link) {
					t.Errorf("log = %s", out)
				}
				f.d.shutdown()
				f.forgetLog()
			})
		}
	}
}

// A folder that only an event named, and only a symlink makes an excluded one, keeps
// the session out after a restart, also with other excludePaths that cover it. It is
// not let in while the file system of the folder does not answer.
func TestAFolderThroughASymlinkHoldsAfterARestart(t *testing.T) {
	for _, byLink := range []bool{true, false} {
		for _, agent := range []string{"", session.AgentCodex} {
			t.Run(fmt.Sprintf("pattern by the link %v, agent %q", byLink, agent), func(t *testing.T) {
				var pattern string
				f, real, link := newLinkedFixture(t, func(real, link string) string {
					pattern = real + "/client-*"
					if byLink {
						pattern = link + "/client-*"
					}
					return pattern
				})
				inside := link + "/client-a"
				if byLink {
					inside = real + "/client-a"
				}
				event := func(cwd, text string) map[string]any {
					ev := prompt(cwd, "", text)
					if agent != "" {
						ev["clued_agent"] = agent
					}
					return ev
				}
				f.sendDoc(t, event(inside, "inside"))
				f.stores(t)
				f.forgetLog()
				for _, paths := range [][]string{{pattern}, {pattern, "/other"}, {pattern}} {
					f = linkedDaemon(t, f.inner, f, paths...)
					f.sendDoc(t, event("/work", "after"))
					f.stores(t)
					if n := f.inLog(t); n != 0 {
						t.Errorf("%q: %d events wait", paths, n)
					}
					f.d.shutdown()
					f.forgetLog()
				}
				if byLink {
					return
				}
				time.Sleep(realpath.KeptFor)
				gone := make(chan struct{})
				defer realpath.Replace(func(name string) (string, error) {
					if strings.HasPrefix(name, link) {
						<-gone
					}
					return filepath.EvalSymlinks(name)
				})()
				// The folder as another process would ask for it, without a last answer.
				markers := filepath.Join(f.d.opts.Config.Dir(), exclusion.DirName)
				marker := exclusion.MarkerPath(markers, "s1")
				if agent != "" {
					marker = exclusion.CodexMarkerPath(markers, "s1")
				}
				raw, err := os.ReadFile(marker)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(marker, bytes.ReplaceAll(raw, []byte(inside), []byte(link+"/client-b")), 0o600); err != nil {
					t.Fatal(err)
				}
				f = linkedDaemon(t, f.inner, f, pattern, "/third")
				f.sendDoc(t, event("/work", "after"))
				f.stores(t)
				if n := f.inLog(t); n != 1 {
					t.Errorf("%d events wait, want 1", n)
				}
				close(gone)
				realpath.Of(context.Background(), link+"/client-b", true)
				f.d.flushWAL(context.Background())
				f.stores(t)
				if n := f.inLog(t); n != 0 {
					t.Errorf("%d events wait after the answer", n)
				}
				f.d.shutdown()
				f.forgetLog()
			})
		}
	}
}

// away has the file system below a folder not answer, until back is called. back
// returns once the names are answered.
func away(t *testing.T, folder string) (back func(names ...string)) {
	t.Helper()
	gone := make(chan struct{})
	t.Cleanup(realpath.Replace(func(name string) (string, error) {
		if strings.HasPrefix(name, folder) {
			<-gone
		}
		return filepath.EvalSymlinks(name)
	}))
	open := sync.OnceFunc(func() { close(gone) })
	t.Cleanup(open)
	return func(names ...string) {
		open()
		for _, name := range names {
			realpath.Of(context.Background(), name, true)
		}
	}
}

// While the file system of a folder does not answer that an event of a session named,
// nothing of the session is stored, whatever folder a later event or line names, also
// after a restart. A session elsewhere goes on. Then it is judged.
func TestASessionWaitsForTheFolderOfAnEventBefore(t *testing.T) {
	for _, agent := range []string{"", session.AgentCodex} {
		for sub, open := range map[string]bool{"/client-a": false, "/open": true} {
			for _, restart := range []bool{false, true} {
				t.Run(fmt.Sprintf("agent %q, %s, restart %v", agent, sub, restart), func(t *testing.T) {
					f, real, link := newLinkedFixture(t, func(real, _ string) string { return real + "/client-*" })
					event := func(id, cwd, text string) map[string]any {
						path := ""
						if agent == "" {
							path = filepath.Join(f.tmp, "projects", "p", id+".jsonl")
						}
						ev := prompt(cwd, path, text)
						ev["session_id"] = id
						if agent != "" {
							ev["clued_agent"] = agent
						}
						return ev
					}
					transcript := filepath.Join(f.tmp, "projects", "p", "s1.jsonl")
					lines := func() int { return len(originals(t, f.inner, "s1", "")) }
					first := 0
					if agent == "" {
						writeLines(t, transcript, in("/work"))
						first = 1
					}
					f.sendDoc(t, event("s1", "/work", "before"))
					f.stores(t, "before")
					eventually(t, "the first line", func() bool { return lines() == first })

					back := away(t, link)
					f.sendDoc(t, event("s1", link+sub, "in it"))
					if agent == "" {
						writeLines(t, transcript, in("/work"))
					}
					if restart {
						f.d.shutdown()
						f.forgetLog()
						f = linkedDaemon(t, f.inner, f, real+"/client-*")
					}
					f.sendDoc(t, event("s1", "/work", "after"))
					f.sendDoc(t, event("s2", "/work", "other"))
					f.d.flushWAL(context.Background())
					f.stores(t, "before", "other")
					if n := f.inLog(t); n != 2 {
						t.Errorf("%d events wait, want 2", n)
					}
					time.Sleep(100 * time.Millisecond) // the tailer looks every few milliseconds
					if n := lines(); n != first {
						t.Errorf("%d lines are stored, want %d", n, first)
					}
					back(link + sub)
					f.d.flushWAL(context.Background())
					f.sendDoc(t, event("s1", "/work", "last"))
					if want := []string{"before", "other"}; open {
						f.stores(t, append(want, "in it", "after", "last")...)
						eventually(t, "the later line", func() bool { return lines() == 2*first })
					} else {
						f.stores(t, want...)
						time.Sleep(50 * time.Millisecond)
						if n := lines(); n != first {
							t.Errorf("%d lines are stored of an excluded session, want %d", n, first)
						}
					}
					if n := f.inLog(t); n != 0 {
						t.Errorf("%d events wait after the answer", n)
					}
					f.d.shutdown()
					f.forgetLog()
				})
			}
		}
	}
}

// The rollouts of a session wait as a whole while the file system of a folder that a
// line of them names does not answer. The rollouts of other sessions go on.
func TestACodexRolloutWaitsForTheFileSystemOfItsFolders(t *testing.T) {
	const other = "01a2b000-0000-7000-8000-000000000009"
	at := "2026-12-23T10:00:00Z"
	for sub, open := range map[string]bool{"/client-a": false, "/open": true} {
		for _, by := range []string{"first line", "later line", "subagent"} {
			for _, restart := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s in %s, restart %v", by, sub, restart), func(t *testing.T) {
					f, real, link := newLinkedFixture(t, func(real, _ string) string { return real + "/client-*" })
					back := away(t, link)
					cwd, child := "/work", ""
					if by == "first line" {
						cwd = link + sub
					}
					text := rolloutText(codexThread, codexThread, at, cwd, 2)
					if by == "later line" {
						text += turnLine(link+sub, "m") + rolloutLines("after", 1)
					}
					path := f.write(t, rolloutName("10-00-00", codexThread), text)
					if by == "subagent" {
						child = rolloutText(codexChild, codexThread, at, link+sub, 1)
						f.write(t, rolloutName("10-00-01", codexChild), child)
					}
					elsewhere := rolloutText(other, other, at, "/work", 1)
					f.write(t, rolloutName("10-00-02", other), elsewhere)
					f.start() // not before all files are there: without the subagent's the session may be stored
					nothing := func() {
						t.Helper()
						f.holds(t, other, "", elsewhere)
						f.sendDoc(t, codexHook("Stop", codexThread, path))
						f.settle()
						time.Sleep(100 * time.Millisecond)
						if n := len(originals(t, f.inner, codexThread, "")) + len(originals(t, f.inner, codexThread, codexChild)); n != 0 {
							t.Errorf("%d lines are stored", n)
						}
						if doc := sessionDoc(f.inner, codexThread); doc != nil {
							t.Errorf("record = %v", doc)
						}
						if evs := hookEvents(t, f.inner); len(evs) != 0 {
							t.Errorf("events = %v", evs)
						}
					}
					nothing()
					if restart {
						f.stop()
						f.stop = nil
						f.d.shutdown()
						f.forgetLog()
						f = linkedDaemon(t, f.inner, f, real+"/client-*")
						f.start()
						nothing()
					}
					back(link + sub)
					f.d.flushWAL(context.Background())
					if open {
						f.holds(t, codexThread, "", text)
						if child != "" {
							f.holds(t, codexThread, codexChild, child)
						}
						if evs := hookEvents(t, f.inner); len(evs) == 0 {
							t.Error("the event is not stored after the answer")
						}
					} else {
						eventually(t, "the session is excluded", func() bool { return f.d.hasLeft(codexThread) })
						nothing()
					}
					if raw, _ := os.ReadFile(f.d.opts.Config.WalPath); bytes.Contains(raw, []byte(`"Stop"`)) {
						t.Errorf("events wait after the answer: %s", raw)
					}
					f.stop()
					f.stop = nil
					f.d.shutdown()
					f.forgetLog()
				})
			}
		}
	}
}

// A session whose files were all looked through waits again once the watch comes upon a
// folder that cannot be told, in a file that the next event does not name.
func TestALaterCodexFileWaitsForTheFileSystemOfItsFolder(t *testing.T) {
	at := "2026-12-23T10:00:00Z"
	f, _, link := newLinkedFixture(t, func(real, _ string) string { return real + "/client-*" })
	f.start()
	text := rolloutText(codexThread, codexThread, at, "/work", 2)
	path := f.write(t, rolloutName("10-00-00", codexThread), text)
	f.holds(t, codexThread, "", text)
	f.sendDoc(t, codexHook("Stop", codexThread, path))
	f.settle()
	n := len(hookEvents(t, f.inner))
	if n == 0 {
		t.Fatal("the first event is not stored")
	}
	back := away(t, link)
	f.write(t, rolloutName("10-00-01", codexChild), rolloutText(codexChild, codexThread, at, link+"/client-a", 1))
	eventually(t, "the watch cannot tell", func() bool { return strings.Contains(f.logs.String(), "could not be stored") })
	f.sendDoc(t, codexHook("Stop", codexThread, path))
	f.settle()
	if got := len(hookEvents(t, f.inner)); got != n {
		t.Errorf("%d events are stored, want %d", got, n)
	}
	back(link + "/client-a")
	eventually(t, "the session is excluded", func() bool { return f.d.hasLeft(codexThread) })
	f.d.flushWAL(context.Background())
	f.settle()
	if got := len(hookEvents(t, f.inner)); got != n || len(originals(t, f.inner, codexThread, codexChild)) != 0 {
		t.Errorf("%d events are stored after the answer, want %d", got, n)
	}
	if raw, _ := os.ReadFile(f.d.opts.Config.WalPath); bytes.Contains(raw, []byte(`"Stop"`)) {
		t.Errorf("events wait after the answer: %s", raw)
	}
	f.stop()
	f.stop = nil
	f.d.shutdown()
	f.forgetLog()
}

// While a pattern does not resolve it counts by its name, and holds nothing up. What was
// judged by it then is judged again once it does, by a line of long ago too.
func TestASessionIsJudgedAgainWhenAPatternResolves(t *testing.T) {
	note := `pattern=excludePaths[1]`
	for _, agent := range []string{"", session.AgentCodex} {
		for _, hooks := range []bool{true, false} {
			if agent == "" && !hooks {
				continue // a transcript is found by its first event
			}
			t.Run(fmt.Sprintf("agent %q, hooks %v", agent, hooks), func(t *testing.T) {
				var back func(...string)
				var pattern string
				_, real, link := newLinkedFixture(t, func(_, link string) string { pattern = link + "/client-*"; return "/other" })
				back = away(t, link)
				f := linkedDaemon(t, linestore.Wrap(memsession.New()), nil, "/other", pattern)
				inside, id, path := real+"/client-a", "s1", ""
				var lines int
				if agent == "" {
					path = filepath.Join(f.tmp, "projects", "p", "s1.jsonl")
					writeLines(t, path, in(inside), in("/work"))
					lines = 2
				} else {
					id = codexThread
					path = f.write(t, rolloutName("10-00-00", id), rolloutText(id, id, "2026-12-23T10:00:00Z", inside, 0)+turnLine("/work", "m"))
					lines = 2
					f.start()
				}
				event := func(text string) {
					if !hooks {
						return
					}
					ev := prompt("/work", path, text)
					ev["session_id"] = id
					if agent != "" {
						ev["clued_agent"] = agent
					}
					f.sendDoc(t, ev)
				}
				var stored []string
				stores := func() {
					t.Helper()
					f.settle()
					// The model that a rollout names is an event without a prompt.
					got := slices.DeleteFunc(f.prompts(t), func(text string) bool { return text == "" })
					if !slices.Equal(got, stored) {
						t.Errorf("stored prompts = %q, want %q", got, stored)
					}
				}
				for _, text := range []string{"one", "two"} {
					if event(text); hooks {
						stored = append(stored, text)
					}
				}
				stores()
				eventually(t, "the lines", func() bool { return len(originals(t, f.inner, id, "")) == lines })
				back(link)
				time.Sleep(realpath.KeptFor + 50*time.Millisecond)
				event("three")
				if agent != "" {
					appendText(t, path, rolloutLines("later", 1))
					eventually(t, "the session is excluded", func() bool { return f.d.hasLeft(id) })
				} else {
					writeLines(t, path, in("/work"))
				}
				stores()
				time.Sleep(50 * time.Millisecond)
				if n := len(originals(t, f.inner, id, "")); n != lines || f.inLog(t) != 0 {
					t.Errorf("%d lines are stored, want %d; %d events wait", n, lines, f.inLog(t))
				}
				if n := strings.Count(f.logs.String(), note); n != 1 || strings.Contains(f.logs.String(), pattern) {
					t.Errorf("log = %s", f.logs.String())
				}
				if f.stop != nil {
					f.stop()
					f.stop = nil
				}
				f.d.shutdown()
				f.forgetLog()
			})
		}
	}
}

// An event that waited in the log is dropped on the replay when a pattern covers its
// folder through a link whose target is not there.
func TestAWaitingEventOfAFolderOnAVolumeThatIsAway(t *testing.T) {
	for _, agent := range []string{"", session.AgentCodex} {
		t.Run(agent, func(t *testing.T) {
			f, real, _ := newLinkedFixture(t, func(_, link string) string { return link + "/client-*" })
			if err := os.RemoveAll(real); err != nil {
				t.Fatal(err)
			}
			ev := prompt(real+"/client-a", "", "one")
			if agent != "" {
				ev["clued_agent"] = agent
			}
			raw, _ := json.Marshal(ev)
			log := f.d.opts.Config.WalPath
			if err := errors.Join(os.MkdirAll(filepath.Dir(log), 0o700), os.WriteFile(log, append(raw, '\n'), 0o600)); err != nil {
				t.Fatal(err)
			}
			f.d.flushWAL(context.Background())
			f.stores(t)
			if n := f.inLog(t); n != 0 {
				t.Errorf("%d events wait", n)
			}
			f.d.shutdown()
			f.forgetLog()
		})
	}
}

// No transcript is tailed by a verdict from before a pattern was resolved.
func TestNoTranscriptIsTailedByAnOldVerdict(t *testing.T) {
	_, real, link := newLinkedFixture(t, func(real, _ string) string { return real })
	back := away(t, link)
	f := linkedDaemon(t, linestore.Wrap(memsession.New()), nil, link+"/client-*")
	path := filepath.Join(f.tmp, "projects", "p", "s1.jsonl")
	writeLines(t, path, in(real+"/client-a"))
	g := f.d.transcripts
	if err := g.mayStore(context.Background(), prompt("/work", path, "one")); err != nil {
		t.Fatal(err)
	}
	tailed := func() bool {
		f.d.mu.Lock()
		defer f.d.mu.Unlock()
		_, is := f.d.tracked["s1"]
		return is
	}
	back(link)
	time.Sleep(realpath.KeptFor + 50*time.Millisecond)
	g.tailLater(prompt("/work", path, "two"), "s1", path, false) // it waits again
	if g.tailTold(); tailed() {
		t.Error("the transcript is tailed by the old verdict")
	}
	if err := g.mayStore(context.Background(), prompt("/work", path, "two")); err != nil {
		t.Fatal(err)
	}
	if !g.store.SessionExcluded(testAccount, "s1") {
		t.Error("the new look does not exclude the session")
	}
	f.d.shutdown()
	f.forgetLog()
}
