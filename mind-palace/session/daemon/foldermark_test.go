package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/catchup"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// lines is how many of the session are stored once the tailers had their time.
func (f *gateFixture) lines(t *testing.T) int {
	t.Helper()
	time.Sleep(100 * time.Millisecond)
	n, err := f.inner.CountTranscriptLines(context.Background(), testAccount, "s1")
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// eventOnly is a session of which one line and one event of /work are stored, and
// that then only an event put into the folder.
func eventOnly(t *testing.T) (f *gateFixture, path string) {
	t.Helper()
	f = newGateFixture(t, linestore.Wrap(memsession.New()), nil)
	path = f.workIn(t, "s1", "/work")
	f.sendDoc(t, prompt("/work", path, "before"))
	f.settle()
	eventually(t, "the first line", func() bool { return f.lines(t) == 1 })
	f.sendDoc(t, prompt("/secret/x", path, "inside"))
	f.stores(t, "before")
	return f, path
}

// No line of the session names the folder, so no look at its files finds it again.
func TestAFolderThatOnlyAnEventNamedHoldsAfterARestart(t *testing.T) {
	f, path := eventOnly(t)
	was := fmt.Sprint(sessionDoc(f.inner, "s1"))
	for _, named := range []string{path, "", path} { // the second names no file
		f = f.restarted(t, nil)
		appendLines(t, path, in("/work"))
		f.sendDoc(t, prompt("/work", named, "after"))
		f.sendDoc(t, prompt("/work", path, "after"))
		f.stores(t, "before")
		if n := f.lines(t); n != 1 || f.inLog(t) != 0 {
			t.Errorf("%d lines are stored, want the first; %d events wait", n, f.inLog(t))
		}
		if doc := fmt.Sprint(sessionDoc(f.inner, "s1")); doc != was {
			t.Errorf("the record is %v, was %v", doc, was)
		}
		f.d.shutdown()
		f.forgetLog()
	}
}

// codexMark is a daemon that excludes /secret over a store and a folder of Codex that
// outlive it.
func codexMark(t *testing.T, inner session.Store, before *codexFixture, capture bool, excludePaths ...string) *codexFixture {
	t.Helper()
	if len(excludePaths) == 0 {
		excludePaths = []string{"/secret"}
	}
	cfg := session.Config{ExcludePaths: excludePaths}
	st, err := redact.FromConfig(inner, cfg, redact.OnePerson())
	if err != nil {
		t.Fatal(err)
	}
	return newCodexFixture(t, agentstore.Wrap(st, adapters.Default()), func(o *Options) {
		if before != nil {
			o.Config = before.d.opts.Config
		}
		o.Config.ExcludePaths, o.Config.CodexCapture = cfg.ExcludePaths, capture
	})
}

// untoldEvent is of a command in an environment, whose folder cannot be told.
func untoldEvent(path string) map[string]any {
	ev := codexEventIn("/work", path, "")
	ev["tool_input"].(map[string]any)["environment_id"] = "e1"
	return ev
}

func codexEventIn(cwd, path, workdir string) map[string]any {
	ev := codexHook("PostToolUse", codexThread, path)
	input := map[string]any{"command": "ls"}
	if workdir != "" {
		input["workdir"] = workdir
	}
	ev["cwd"], ev["tool_name"], ev["tool_input"], ev["tool_response"] = cwd, "Bash", input, "printed"
	return ev
}

// The same for a session of Codex, with and without the capture of its files.
func TestAFolderThatOnlyACodexEventNamedHoldsAfterARestart(t *testing.T) {
	for name, inside := range map[string]func(path string) map[string]any{
		"its folder":              func(path string) map[string]any { return codexEventIn("/secret", path, "") },
		"one that cannot be told": untoldEvent,
		"of its command":          func(path string) map[string]any { return codexEventIn("/work", path, "../secret") },
	} {
		for _, capture := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, capture %v", name, capture), func(t *testing.T) {
				inner := linestore.Wrap(memsession.New())
				f := codexMark(t, inner, nil, capture).start()
				text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1)
				file := f.write(t, rolloutName("10-00-00", codexThread), text)
				path, stored := file, ""
				if !capture {
					path = "" // the daemon logs a path that it does not follow
				}
				if capture {
					stored = text
					f.holds(t, codexThread, "", text)
				}
				f.sendDoc(t, codexEventIn("/work", path, ""))
				f.settle()
				n := len(hookEvents(t, inner))
				f.sendDoc(t, inside(path))
				f.settle()
				f.left(t, codexThread)
				f.stop()
				f.stop = nil
				f.d.shutdown()

				appendText(t, file, rolloutLines("the answer", 1))
				f = codexMark(t, inner, f, capture).start() // the watch can be first
				time.Sleep(100 * time.Millisecond)
				f.sendDoc(t, codexEventIn("/work", path, ""))
				f.settle()
				if got := len(hookEvents(t, inner)); n == 0 || got != n {
					t.Errorf("%d events are stored, want %d", got, n)
				}
				if stored != "" {
					f.holds(t, codexThread, "", stored)
				} else if got := originals(t, inner, codexThread, ""); len(got) != 0 {
					t.Errorf("stored %q", got)
				}
				f.left(t, codexThread)
			})
		}
	}
}

// under is restarted with other excludePaths.
func (f *gateFixture) under(t *testing.T, excludePaths ...string) *gateFixture {
	t.Helper()
	f.d.shutdown()
	st, err := redact.FromConfig(f.inner, session.Config{ExcludePaths: excludePaths}, redact.OnePerson())
	if err != nil {
		t.Fatal(err)
	}
	next := newCodexFixture(t, st, func(o *Options) {
		o.Config = f.d.opts.Config
		o.Config.ExcludePaths = excludePaths
	})
	next.tmp = f.tmp
	return &gateFixture{next, f.inner}
}

// marker is the file of the session s1.
func (f *codexFixture) marker() string {
	return exclusion.MarkerPath(filepath.Join(f.d.opts.Config.Dir(), exclusion.DirName), "s1")
}

// The file is there when the hook is answered, says no more than it has to, and is
// for this user alone.
func TestTheMarkerOfAnEvent(t *testing.T) {
	f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
	content := func(folders string) string {
		return `{"version":1,"rules":"` + exclusion.RulesHash([]string{"/secret"}) + `","folders":[` + folders + `]}`
	}
	for _, c := range []struct{ cwd, folders string }{
		{"/work", ""}, {"/secret/x", `"/secret/x"`}, {"/secret/x", `"/secret/x"`}, {"/work", `"/secret/x"`}, {"/secret", `"/secret/x","/secret"`},
	} {
		f.sendDoc(t, prompt(c.cwd, "", "text"))
		raw, err := os.ReadFile(f.marker())
		if c.folders == "" {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a marker without an excluded folder: %q, %v", raw, err)
			}
			continue
		}
		if string(raw) != content(c.folders) {
			t.Errorf("after an event of %s: %q, %v, want %q", c.cwd, raw, err, content(c.folders))
		}
	}
	info, err := os.Stat(f.marker())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
	files, _ := os.ReadDir(filepath.Dir(f.marker()))
	files = slices.DeleteFunc(files, func(e os.DirEntry) bool { return e.Name() == "s1-excluded.lock" })
	if len(files) != 1 || files[0].Name() != "s1-excluded.json" {
		t.Errorf("files = %v", files)
	}
}

// What a line says is found again, so nothing is kept of it. Neither is anything of
// a session that was in no such folder.
func TestALineLeavesNoMarker(t *testing.T) {
	f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
	path := f.workIn(t, "s1", "/work")
	f.sendDoc(t, prompt("/work", path, "before"))
	eventually(t, "the first line", func() bool { return f.lines(t) == 1 })
	appendLines(t, path, in("/secret/x"))
	eventually(t, "the end of the session", func() bool { return f.d.transcripts.store.SessionExcluded(testAccount, "s1") })
	f.sendDoc(t, prompt("/work", path, "after"))
	f = f.restarted(t, nil)
	f.sendDoc(t, prompt("/work", path, "after"))
	f.stores(t, "before")
	f.left(t, "s1")

	c := codexMark(t, linestore.Wrap(memsession.New()), nil, true).start()
	c.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/secret", 1))
	eventually(t, "the end of the session", func() bool { return strings.Contains(c.logs.String(), "not stored further") })
	c.left(t, codexThread)
	for _, d := range []*Daemon{f.d, c.d} {
		if files, err := os.ReadDir(filepath.Join(d.opts.Config.Dir(), exclusion.DirName)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("kept: %v, %v", files, err)
		}
	}
}

// Whatever comes first after a restart, nothing more is stored.
func TestTheFirstThingAfterARestart(t *testing.T) {
	for _, first := range []string{"log", "telemetry"} {
		t.Run(first, func(t *testing.T) {
			f, path := eventOnly(t)
			f = f.restarted(t, nil)
			if first == "log" {
				if err := f.d.appendWAL(prompt("/work", path, "waited")); err != nil {
					t.Fatal(err)
				}
				f.d.flushWAL(context.Background())
			} else {
				body := `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"eventName":"claude_code.api_request","timeUnixNano":"1760436000000000000","attributes":[{"key":"session.id","value":{"stringValue":"s1"}}]}]}]}]}`
				res, err := http.Post(f.srv.URL+"/v1/logs", "application/json", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				res.Body.Close()
				got, err := f.inner.OtelEvents(context.Background(), session.OtelQuery{AccountID: testAccount, SessionIDs: []string{"s1"}})
				if res.StatusCode != http.StatusOK || len(got) != 0 || err != nil {
					t.Errorf("status %d, telemetry %v, %v", res.StatusCode, got, err)
				}
			}
			f.stores(t, "before")
			if n := f.lines(t); n != 1 || f.inLog(t) != 0 {
				t.Errorf("%d lines are stored, %d events wait", n, f.inLog(t))
			}
			f.left(t, "s1")
		})
	}
}

// Other excludePaths let the session back in only when they leave out no folder that
// an event named.
func TestAMarkerUnderOtherExcludePaths(t *testing.T) {
	f, path := eventOnly(t)
	f = f.under(t, "/secret/x", "/other")
	f.sendDoc(t, prompt("/work", path, "still"))
	f.stores(t, "before")
	f.left(t, "s1")
	raw := readText(t, f.marker())
	if !strings.Contains(raw, exclusion.RulesHash([]string{"/secret/x", "/other"})) || !strings.Contains(raw, `["/secret/x"]`) {
		t.Errorf("the marker does not name the present rules: %s", raw)
	}

	f = f.under(t, "/other")
	f.sendDoc(t, prompt("/work", path, "let in"))
	f.stores(t, "before", "let in")
	if now := readText(t, f.marker()); now != raw {
		t.Errorf("the marker is %s, was %s", now, raw)
	}

	f = f.under(t, "/secret")
	f.sendDoc(t, prompt("/work", path, "out again"))
	f.stores(t, "before", "let in")
	f.left(t, "s1")
}

// A marker that does not say which folder it was excludes the session under all
// excludePaths. Nothing is stored while one cannot be read.
func TestADamagedMarker(t *testing.T) {
	for name, raw := range map[string]string{
		"damaged": `{"version":1,"ru`, "of another version": `{"version":2,"rules":"x","folders":[]}`, "without folders": `{"version":1,"rules":"x"}`, "empty": "",
	} {
		t.Run(name, func(t *testing.T) {
			f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
			writeText(t, f.marker(), raw)
			f.sendDoc(t, prompt("/work", f.workIn(t, "s1", "/work"), "text"))
			f.stores(t)
			f.left(t, "s1")
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
		if err := os.MkdirAll(f.marker(), 0o700); err != nil { // no file
			t.Fatal(err)
		}
		path := f.workIn(t, "s1", "/work")
		f.sendDoc(t, prompt("/work", path, "text"))
		f.d.flushWAL(context.Background())
		f.stores(t)
		if n := f.lines(t); n != 0 || f.inLog(t) != 1 {
			t.Errorf("%d lines are stored, %d events wait", n, f.inLog(t))
		}
		f.waiting(t, "s1")
		if err := os.Remove(f.marker()); err != nil {
			t.Fatal(err)
		}
		f.d.flushWAL(context.Background())
		f.stores(t, "text")
	})
}

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// closed makes the folder of the markers one in which nothing can be written, until
// open is called.
func (f *codexFixture) closed(t *testing.T) (open func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	dir := filepath.Dir(f.marker())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	open = func() { _ = os.Chmod(dir, 0o700) }
	t.Cleanup(open)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	return open
}

// When the marker cannot be written, the event waits, and tells it to the next
// daemon. Nothing of the session is stored meanwhile, but for the record that was
// announced before.
func TestAMarkerThatCannotBeWritten(t *testing.T) {
	f := newGateFixture(t, linestore.Wrap(memsession.New()), func(o *Options) {
		o.Git = func(context.Context, string) (string, string) {
			time.Sleep(20 * time.Millisecond) // the record comes after the event
			return "", ""
		}
	})
	path := f.workIn(t, "s1", "/work")
	open := f.closed(t)
	f.sendDoc(t, prompt("/work", "", "before"))
	f.sendDoc(t, prompt("/secret/x", path, "inside"))
	f.sendDoc(t, prompt("/work", path, "after"))
	f.d.flushWAL(context.Background())
	f.stores(t, "before")
	if doc := sessionDoc(f.inner, "s1"); doc == nil || doc["cwd"] != "/work" {
		t.Errorf("record = %v, want that of the first event", doc)
	}
	if n := f.lines(t); n != 0 || f.inLog(t) != 1 {
		t.Errorf("%d lines are stored, %d events wait, want that from the folder", n, f.inLog(t))
	}
	f.waiting(t, "s1")

	f = f.restarted(t, nil)
	f.sendDoc(t, prompt("/work", path, "after"))
	f.stores(t, "before")
	if n := f.lines(t); n != 0 || f.inLog(t) != 1 {
		t.Errorf("%d lines are stored, %d events wait, want that from the folder", n, f.inLog(t))
	}
	f.left(t, "s1")

	open()
	f.d.flushWAL(context.Background())
	f.stores(t, "before")
	if n := f.inLog(t); n != 0 || !strings.Contains(readText(t, f.marker()), `["/secret/x"]`) {
		t.Errorf("%d events wait, the marker is %s", n, readText(t, f.marker()))
	}
}

// The same for Codex, whose files the watch reads without an event.
func TestAMarkerOfCodexThatCannotBeWritten(t *testing.T) {
	inner := linestore.Wrap(memsession.New())
	f := codexMark(t, inner, nil, true)
	open := f.closed(t)
	waits := func() int { return strings.Count(readText(t, f.d.opts.Config.WalPath), `"PostToolUse"`) }
	f.sendDoc(t, codexEventIn("/work", "", "../secret"))
	f.sendDoc(t, codexEventIn("/work", "", ""))
	f.d.flushWAL(context.Background())
	f.settle()
	if n := len(hookEvents(t, inner)); n != 0 || waits() != 1 {
		t.Errorf("%d events are stored, %d wait", n, waits())
	}
	f.logs.mu.Lock()
	if out := f.logs.buf.String(); strings.Count(out, "not stored further") != 1 || strings.Count(out, "wait in the write-ahead log") != 1 {
		t.Errorf("log = %s", out)
	}
	f.logs.buf.Reset()
	f.logs.mu.Unlock()
	f.d.shutdown()

	f = codexMark(t, inner, f, true)
	f.write(t, rolloutName("10-00-00", codexThread), rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1))
	f.start()
	eventually(t, "the end of the session", func() bool { return strings.Contains(f.logs.String(), "not stored further") })
	f.left(t, codexThread)
	open()
	f.d.flushWAL(context.Background())
	f.settle()
	if n := len(hookEvents(t, inner)); n != 0 || waits() != 0 || len(originals(t, inner, codexThread, "")) != 0 {
		t.Errorf("%d events are stored, %d wait", n, waits())
	}
	raw := readText(t, exclusion.CodexMarkerPath(filepath.Dir(f.marker()), codexThread))
	if !strings.Contains(raw, `"/secret"`) {
		t.Errorf("the marker is %s", raw)
	}
}

// Nothing of a Codex session is stored while its marker cannot be read.
func TestAMarkerOfCodexThatCannotBeRead(t *testing.T) {
	inner := linestore.Wrap(memsession.New())
	f := codexMark(t, inner, nil, true)
	marker := exclusion.CodexMarkerPath(filepath.Dir(f.marker()), codexThread)
	if err := os.MkdirAll(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	text := rolloutText(codexThread, codexThread, "2026-12-23T10:00:00Z", "/work", 1)
	path := f.write(t, rolloutName("10-00-00", codexThread), text)
	f.start()
	f.sendDoc(t, codexEventIn("/work", path, ""))
	time.Sleep(100 * time.Millisecond)
	if n, lines := len(hookEvents(t, inner)), originals(t, inner, codexThread, ""); n != 0 || len(lines) != 0 {
		t.Errorf("%d events and %d lines are stored", n, len(lines))
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	f.d.flushWAL(context.Background())
	eventually(t, "the file", func() bool { return len(originals(t, inner, codexThread, "")) == 2 })
	if n := len(hookEvents(t, inner)); n == 0 {
		t.Error("the event is not stored")
	}
	f.stop()
	f.stop = nil
	f.logs.mu.Lock()
	defer f.logs.mu.Unlock()
	if out := f.logs.buf.String(); !strings.Contains(out, "wait in the write-ahead log") || !strings.Contains(out, "could not be stored; it is tried again") {
		t.Errorf("log = %s", out)
	}
	f.logs.buf.Reset()
}

// The hooks of remote mode and the daemon take each other's files.
func TestAMarkerHoldsAfterAChangeOfTheMode(t *testing.T) {
	rules := []string{"/secret"}
	hooks := func(f *codexFixture) (*catchup.Exclusion, catchup.Codex) {
		dir := filepath.Dir(f.marker())
		return catchup.NewExclusion(rules, f.d.opts.Config.ProjectsDir, dir),
			catchup.Codex{StateDir: dir, ExcludePaths: rules, Excluded: redact.ExcludedFolder(rules)}
	}
	ctx := context.Background()
	t.Run("to remote", func(t *testing.T) {
		f := codexMark(t, linestore.Wrap(memsession.New()), nil, false)
		f.sendDoc(t, prompt("/secret", "", "inside"))
		f.sendDoc(t, codexEventIn("/secret", "", ""))
		f.settle()
		f.left(t, codexThread)
		claude, cdx := hooks(f)
		if err := claude.MayStore(ctx, prompt("/work", "", "")); !errors.Is(err, codex.ErrExcluded) {
			t.Errorf("Claude Code: %v", err)
		}
		if _, err := cdx.MayStore(ctx, codexEventIn("/work", "", "")); !errors.Is(err, codex.ErrExcluded) {
			t.Errorf("Codex: %v", err)
		}
	})
	t.Run("to local", func(t *testing.T) {
		inner := linestore.Wrap(memsession.New())
		f := codexMark(t, inner, nil, false)
		claude, cdx := hooks(f)
		if err := claude.MayStore(ctx, prompt("/secret", "", "")); !errors.Is(err, codex.ErrExcluded) {
			t.Fatal(err)
		}
		if _, err := cdx.MayStore(ctx, codexEventIn("/secret", "", "")); !errors.Is(err, codex.ErrExcluded) {
			t.Fatal(err)
		}
		f.sendDoc(t, prompt("/work", "", "after"))
		f.sendDoc(t, codexEventIn("/work", "", ""))
		f.settle()
		if evs := hookEvents(t, inner); len(evs) != 0 {
			t.Errorf("stored %v", evs)
		}
		f.left(t, "s1", codexThread)
	})
}

// Without excludePaths no marker is asked for or written.
func TestNoMarkerWithoutExcludePaths(t *testing.T) {
	f := newCodexFixture(t, linestore.Wrap(memsession.New()), nil)
	writeText(t, f.marker(), `{"version":1,"rules":"x"}`)
	f.sendDoc(t, prompt("/secret", "", "text"))
	f.settle()
	if !slices.ContainsFunc(hookEvents(t, f.store), func(ev session.Doc) bool { return ev["prompt"] == "text" }) {
		t.Error("the event is not stored")
	}
}

// A folder that cannot be told can be an excluded one under any excludePaths.
func TestAFolderThatCannotBeToldHoldsUnderOtherExcludePaths(t *testing.T) {
	inner := linestore.Wrap(memsession.New())
	f := codexMark(t, inner, nil, false)
	f.sendDoc(t, untoldEvent(""))
	f.settle()
	f.left(t, codexThread)
	for _, rules := range []string{"/secret", "/other", "/third"} {
		f.d.shutdown()
		f = codexMark(t, inner, f, false, rules)
		f.sendDoc(t, codexEventIn("/work", "", ""))
		f.settle()
		if evs := hookEvents(t, inner); len(evs) != 0 {
			t.Errorf("%s: stored %v", rules, evs)
		}
		f.left(t, codexThread)
		want := `{"version":1,"rules":"` + exclusion.RulesHash([]string{rules}) + `","folders":[],"untold":true}`
		if raw := readText(t, exclusion.CodexMarkerPath(filepath.Dir(f.marker()), codexThread)); raw != want {
			t.Errorf("the marker is %s, want %s", raw, want)
		}
	}
}

// A daemon and hooks of remote mode, as while the mode changes, each add the folders
// of their events. An event that had to wait too long comes again, from the
// write-ahead log.
func TestADaemonAndAHookThatWriteAMarkerAtOnce(t *testing.T) {
	const events = 12
	rules := []string{"/secret"}
	for _, agent := range []string{"Claude Code", "Codex"} {
		t.Run(agent, func(t *testing.T) {
			f := codexMark(t, linestore.Wrap(memsession.New()), nil, false)
			dir, marker := filepath.Dir(f.marker()), f.marker()
			event := func(cwd string) session.Doc { return prompt(cwd, "", "text") }
			hook := func(cwd string) error {
				return catchup.NewExclusion(rules, f.d.opts.Config.ProjectsDir, dir).MayStore(context.Background(), event(cwd))
			}
			if agent == "Codex" {
				marker = exclusion.CodexMarkerPath(dir, codexThread)
				event = func(cwd string) session.Doc { return codexEventIn(cwd, "", "") }
				hook = func(cwd string) error {
					c := catchup.Codex{StateDir: dir, ExcludePaths: rules, Excluded: redact.ExcludedFolder(rules)}
					_, err := c.MayStore(context.Background(), event(cwd))
					return err
				}
			}
			var want []string
			start := make(chan struct{})
			var all sync.WaitGroup
			for i := range events {
				ours, theirs := fmt.Sprintf("/secret/daemon%02d", i), fmt.Sprintf("/secret/hook%02d", i)
				want = append(want, ours, theirs)
				all.Go(func() {
					<-start
					_, _ = f.d.ingest.Handle(context.Background(), event(ours))
				})
				all.Go(func() {
					<-start
					err := hook(theirs)
					for until := time.Now().Add(time.Minute); errors.Is(err, catchup.ErrUntold) && time.Now().Before(until); {
						err = hook(theirs)
					}
					if !errors.Is(err, codex.ErrExcluded) {
						t.Errorf("%s: %v", theirs, err)
					}
				})
			}
			close(start)
			all.Wait()
			f.d.flushWAL(context.Background())
			var got struct{ Folders []string }
			if err := json.Unmarshal([]byte(readText(t, marker)), &got); err != nil {
				t.Fatal(err)
			}
			slices.Sort(got.Folders)
			slices.Sort(want)
			if !slices.Equal(got.Folders, want) {
				t.Errorf("%d folders are kept of %d: %q", len(got.Folders), len(want), got.Folders)
			}
			f.settle()
			if evs := hookEvents(t, f.store); len(evs) != 0 {
				t.Errorf("stored %v", evs)
			}
			f.logsForget() // an event may have waited
		})
	}
}

func (f *codexFixture) logsForget() {
	f.logs.mu.Lock()
	defer f.logs.mu.Unlock()
	f.logs.buf.Reset()
}

// While a marker cannot be read, no line of the session is tailed, whichever gate it
// is that cannot tell. The event and the lines are judged once it can be.
func TestNoLineIsTailedWhileAMarkerCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	folder := func(t *testing.T, f *gateFixture) (open func()) {
		dir := filepath.Dir(f.marker())
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		open = func() { _ = os.Chmod(dir, 0o700) }
		t.Cleanup(open)
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		return open
	}
	codexs := func(t *testing.T, f *gateFixture) (open func()) {
		path := exclusion.CodexMarkerPath(filepath.Dir(f.marker()), "s1")
		if err := os.MkdirAll(path, 0o700); err != nil { // no file
			t.Fatal(err)
		}
		return func() { _ = os.Remove(path) }
	}
	for _, c := range []struct {
		name, agent string
		close       func(*testing.T, *gateFixture) func()
		waits       int
	}{
		{"the folder", "claude-code", folder, 1},
		{"the folder, no agent", "", folder, 1},
		{"Codex's marker", "claude-code", codexs, 0}, // it says nothing of Claude Code
		{"Codex's marker, no agent", "", codexs, 1},
	} {
		for _, excluded := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, excluded %v", c.name, excluded), func(t *testing.T) {
				f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
				path := f.workIn(t, "s1", "/work")
				lines, prompts := 1, []string{"after"}
				if excluded {
					f.sendDoc(t, prompt("/secret/x", "", "inside"))
					lines, prompts = 0, nil
				}
				f = f.restarted(t, nil)
				open := c.close(t, f)
				if c.name == "Codex's marker, no agent" && !excluded {
					// As a record of telemetry does: the transcript gate has told the session.
					if err := f.d.transcripts.mayStore(context.Background(), prompt("/work", path, "")); err != nil {
						t.Fatal(err)
					}
				}
				ev := prompt("/work", path, "after")
				if c.agent != "" {
					ev["clued_agent"] = c.agent
				}
				f.sendDoc(t, ev)
				f.d.flushWAL(context.Background())
				if c.waits > 0 {
					f.stores(t)
					if n := f.lines(t); n != 0 {
						t.Errorf("%d lines are stored while the event waits", n)
					}
				}
				if n := f.inLog(t); n != c.waits {
					t.Errorf("%d events wait, want %d", n, c.waits)
				}
				open()
				f.d.flushWAL(context.Background())
				f.stores(t, prompts...)
				eventually(t, "the lines", func() bool { return f.lines(t) == lines })
				if n := f.inLog(t); n != 0 {
					t.Errorf("%d events still wait", n)
				}
				f.logsForget()
			})
		}
	}
}

// An event that names no agent waits for Codex's marker, but its folder counts at once
// for a session of Claude Code that is stored already.
func TestTheFolderOfAnEventThatWaitsForCodexsMarkerCountsAtOnce(t *testing.T) {
	f := newGateFixture(t, linestore.Wrap(memsession.New()), nil)
	path := f.workIn(t, "s1", "/work")
	before := prompt("/work", path, "before")
	before["clued_agent"] = "claude-code"
	f.sendDoc(t, before)
	eventually(t, "the first line", func() bool { return f.lines(t) == 1 })
	codexs := exclusion.CodexMarkerPath(filepath.Dir(f.marker()), "s1")
	if err := os.MkdirAll(codexs, 0o700); err != nil { // no file
		t.Fatal(err)
	}
	f.sendDoc(t, prompt("/secret/x", path, "inside"))
	after := prompt("/work", path, "after")
	after["clued_agent"] = "claude-code"
	f.sendDoc(t, after)
	f.stores(t, "before")
	if err := os.Remove(codexs); err != nil {
		t.Fatal(err)
	}
	f.d.flushWAL(context.Background())
	f.stores(t, "before")
	if n := f.inLog(t); n != 0 {
		t.Errorf("%d events still wait", n)
	}
	f.logsForget()
}
