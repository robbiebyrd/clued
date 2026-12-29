package cli

import (
	"bytes"
	"context"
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
)

func linkedFolder(t *testing.T) (real, link string) {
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
	return real, link
}

// sendsNothing is nothing, but for the queries by which a hook reads what it shows
// for a folder that is there.
func (r *claudeRelay) sendsNothing() {
	r.t.Helper()
	noneWrites(r.t, "the hook", r.writes())
}

func (c *codexRelay) sendsNothing(what string) {
	c.t.Helper()
	noneWrites(c.t, what, c.writes())
}

func noneWrites(t *testing.T, what string, requests []string) {
	t.Helper()
	for _, w := range requests {
		if !strings.HasSuffix(w, "/memory-events") && !strings.HasSuffix(w, "/sessions/find") {
			t.Errorf("%s: request %q, want none that writes", what, w)
		}
	}
}

// A hook sends nothing of a session whose folder is excluded through a symlink, and
// neither does `session backfill`.
func TestARemoteSessionExcludedThroughASymlinkIsNotSent(t *testing.T) {
	real, link := linkedFolder(t)
	for name, c := range map[string]struct{ pattern, inside string }{
		"pattern by the link":      {link + "/client-*", real + "/client-a"},
		"pattern by the real path": {real + "/client-*", link + "/client-a"},
	} {
		for by, first := range map[string]func(r *claudeRelay){
			"event": func(r *claudeRelay) { r.event("PostToolUse", c.inside, "event a") },
			"line":  func(r *claudeRelay) { r.line(c.inside, "line a") },
			"subagent": func(r *claudeRelay) {
				if err := errors.Join(os.MkdirAll(filepath.Dir(r.subagent), 0o700),
					os.WriteFile(r.subagent, []byte(lineIn(c.inside, "line a")+"\n"), 0o600)); err != nil {
					r.t.Fatal(err)
				}
			},
		} {
			t.Run(name+", "+by, func(t *testing.T) {
				r := newClaudeRelay(t, excluding(c.pattern))
				first(r)
				r.step("/work", "b")
				r.sendsNothing()
				r.want("")
				r.waiting(0)
				if by != "event" { // which is in no file
					r.forget()
				}
				if got := r.backfill(); fmt.Sprint(got) != "map[left_out:1 lines:0 sessions:0]" {
					t.Errorf("backfill = %v", got)
				}
				r.sendsNothing()
			})
		}
	}
}

// While the file system of a folder does not answer, the event waits, and the hook
// ends.
func TestARemoteEventWaitsForTheFileSystemOfItsFolder(t *testing.T) {
	real, link := linkedFolder(t)
	r := newClaudeRelay(t, excluding(real+"/client-*"))
	gone := make(chan struct{})
	defer realpath.Replace(func(name string) (string, error) {
		if strings.HasPrefix(name, link) {
			<-gone
		}
		return filepath.EvalSymlinks(name)
	})()
	r.step(link+"/client-a", "a")
	r.sendsNothing()
	r.waiting(1)
	if got := r.backfill(); fmt.Sprint(got) != "map[left_out:0 lines:0 sessions:0 untold:1]" {
		t.Errorf("backfill = %v", got)
	}
	close(gone)
	realpath.Of(context.Background(), link+"/client-a", true) // the answer is there
	r.step("/work", "b")
	r.sendsNothing()
	r.want("")
	r.waiting(0)
}

// away has the file system below a folder not answer, until back is called, which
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

// While an event waits for the file system of its folder, no later hook sends anything
// of its session, whatever folder it names itself.
func TestARemoteSessionWaitsForTheFolderOfAnEventBefore(t *testing.T) {
	for sub, sent := range map[string]string{"/client-a": "first | first", "/open": "first in it after last | first after last"} {
		t.Run(sub, func(t *testing.T) {
			real, link := linkedFolder(t)
			r := newClaudeRelay(t, excluding(real+"/client-*"))
			r.step("/work", "first")
			r.writes()
			back := away(t, link)
			r.event("PostToolUse", link+sub, "event in it")
			r.sendsNothing()
			r.step("/work", "after")
			r.sendsNothing()
			r.waiting(2)
			back(link + sub)
			r.step("/work", "last")
			r.waiting(0)
			got := strings.Fields(strings.Split(r.sent(), "|")[0])
			slices.Sort(got)
			want := strings.Fields(strings.Split(sent, "|")[0])
			slices.Sort(want)
			if !slices.Equal(got, want) || strings.Split(r.sent(), "|")[1] != strings.Split(sent, "|")[1] {
				t.Errorf("the server has %q, want %q (events | lines)", r.sent(), sent)
			}
		})
	}
}

// Of a session of Codex nothing is sent while the file system does not answer of a
// folder that a line, an event, an event before or the marker names, and nothing is
// kept that takes the folder for one outside. `session backfill --codex` reports the
// file. Then the session is judged. Each hook is a relay run of its own.
func TestARemoteCodexSessionWaitsForTheFileSystemOfItsFolders(t *testing.T) {
	line := func(cwd string) string {
		return fmt.Sprintf(`{"timestamp":"2026-12-22T10:00:02Z","type":"turn_context","payload":{"cwd":%q,"model":"m"}}`+"\n", cwd)
	}
	for sub, open := range map[string]bool{"/client-a": false, "/open": true} {
		for _, by := range []string{"line", "event", "event before", "marker"} {
			if by == "marker" && open {
				continue // it is written for an excluded folder only
			}
			t.Run(by+" in "+sub, func(t *testing.T) {
				real, link := linkedFolder(t)
				far := link + sub
				r, path := markedCodex(t, excluding(real+"/client-*"))
				first := r.stored(codexSession, "")
				if by == "marker" {
					r.hook(command(codexSession, path, far, "inside", nil))
					r.sendsNothing("the event inside")
					// Another name of the folder, which no process has asked for.
					raw, err := os.ReadFile(r.marker())
					if err != nil {
						t.Fatal(err)
					}
					far = link + "/client-b"
					if err := os.WriteFile(r.marker(), bytes.ReplaceAll(raw, []byte(link+sub), []byte(far)), 0o600); err != nil {
						t.Fatal(err)
					}
					withConfig(t, r.configPath, excluding(real+"/client-*", "/other"))
				}
				back := away(t, link)
				switch by {
				case "line":
					appendText(t, path, line(far))
				case "event":
					r.hook(command(codexSession, path, "/work", "in it", map[string]any{"command": "ls", "workdir": far}))
					r.sendsNothing("the event")
				case "event before":
					withConfig(t, r.configPath, map[string]any{"codexCapture": false})
					r.hook(command(codexSession, path, far, "in it", nil))
					r.sendsNothing("the event")
					withConfig(t, r.configPath, map[string]any{"codexCapture": true})
				}
				for _, text := range []string{"after", "again"} {
					r.step(path, text)
					r.sendsNothing(text)
				}
				if got := r.stored(codexSession, ""); got != first {
					t.Errorf("stored = %q, want %q", got, first)
				}
				out := runSessionConfig(t, r.configPath, "backfill", "--codex")
				if out.code != 0 || !strings.Contains(out.stdout, `"reason": "unreadable"`) || !strings.Contains(out.stdout, `"lines": 0`) {
					t.Errorf("backfill = %+v", out)
				}
				back(far)
				r.step(path, "last")
				if open {
					r.sendsAll(path, "after the answer")
				} else {
					r.sendsNothing("after the answer")
					if got := r.stored(codexSession, ""); got != first {
						t.Errorf("stored = %q, want %q", got, first)
					}
				}
				if raw, _ := os.ReadFile(filepath.Join(r.configDir, "events.wal")); len(bytes.TrimSpace(raw)) != 0 {
					t.Errorf("events wait after the answer: %s", raw)
				}
			})
		}
	}
}

// A session that hooks sent while a pattern did not resolve is looked through again once
// it does. Each hook is a relay run of its own.
func TestARemoteSessionIsJudgedAgainWhenAPatternResolves(t *testing.T) {
	noted := func(t *testing.T, configDir, link string) {
		t.Helper()
		raw, _ := os.ReadFile(filepath.Join(configDir, "hook.log"))
		if n := strings.Count(string(raw), "excludePaths[1] counts by its written name"); n != 1 || strings.Contains(string(raw), link) {
			t.Errorf("hook.log = %s", raw)
		}
	}
	t.Run("Claude Code", func(t *testing.T) {
		real, link := linkedFolder(t)
		r := newClaudeRelay(t, excluding("/other", link+"/client-*"))
		back := away(t, link)
		r.line(real+"/client-a", "line a")
		r.step("/work", "b")
		r.step("/work", "c")
		r.want("b c | a b c")
		noted(t, r.configDir, link)
		r.writes()
		back(link)
		time.Sleep(realpath.KeptFor + 50*time.Millisecond)
		r.step("/work", "d")
		r.sendsNothing()
		r.want("b c | a b c")
		r.waiting(0)
	})
	t.Run("Codex", func(t *testing.T) {
		real, link := linkedFolder(t)
		back := away(t, link)
		r := newCodexRelay(t, excluding("/other", link+"/client-*"))
		path := r.write(codexFile, strings.ReplaceAll(rolloutMeta(codexSession), "/work", real+"/client-a")+
			`{"timestamp":"2026-12-22T10:00:02Z","type":"turn_context","payload":{"cwd":"/work","model":"m"}}`+"\n")
		r.step(path, "a")
		r.sendsAll(path, "a")
		r.step(path, "b")
		r.sendsAll(path, "b")
		first := r.stored(codexSession, "")
		noted(t, r.configDir, link)
		back(link)
		time.Sleep(realpath.KeptFor + 50*time.Millisecond)
		r.step(path, "c")
		r.sendsNothing("after the answer")
		if got := r.stored(codexSession, ""); got != first {
			t.Errorf("stored = %q, want %q", got, first)
		}
	})
}
