package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex/codextest"
)

// markedCodex is a Codex session that was sent, whose rollout names /work alone, and
// its rollout. Each hook is a relay run of its own.
func markedCodex(t *testing.T, more map[string]any) (r *codexRelay, path string) {
	t.Helper()
	r = newCodexRelay(t, more)
	path = r.write(codexFile, rolloutMeta(codexSession))
	r.step(path, "first")
	if len(r.writes()) == 0 {
		t.Fatal("the session is not sent")
	}
	return r, path
}

// step is a hook in /work after a line of the same text.
func (c *codexRelay) step(path, text string) {
	c.t.Helper()
	appendText(c.t, path, codexSays(text))
	c.hook(command(codexSession, path, "/work", text, map[string]any{"command": "ls"}))
}

func (c *codexRelay) nothing(what string) {
	c.t.Helper()
	if w := c.writes(); len(w) != 0 {
		c.t.Errorf("%s: requests = %q, want none that writes", what, w)
	}
}

func (c *codexRelay) sendsAll(path, what string) {
	c.t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		c.t.Fatal(err)
	}
	if c.count("POST "+hookEventsPath) == 0 || c.stored(codexSession, "") != string(raw) {
		c.t.Errorf("%s: requests = %q, stored = %q; want the event and all lines", what, c.requests, c.stored(codexSession, ""))
	}
}

func (c *codexRelay) marker() string {
	sum := sha256.Sum256([]byte(codexSession))
	return filepath.Join(c.configDir, catchupDirName, "codex-"+hex.EncodeToString(sum[:8])+"-excluded.json")
}

// A folder that only a hook event named is in no rollout, so the marker keeps it.
func TestACodexFolderThatOnlyAnEventNamedOutlivesAChangeOfTheRules(t *testing.T) {
	for name, c := range map[string]struct {
		cwd     string
		input   map[string]any
		covered [][]string // rules that still cover the folder
		capture bool
	}{
		"its cwd":               {"/secret/x", nil, [][]string{{"/secret", "/other"}, {"/secret/x"}}, true},
		"a command's folder":    {"/work", map[string]any{"command": "ls", "workdir": "../secret/x"}, [][]string{{"/secret", "/other"}, {"/secret/x"}}, true},
		"with codexCapture off": {"/secret/x", nil, [][]string{{"/secret/x"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r, path := markedCodex(t, map[string]any{"excludePaths": []string{"/secret"}, "codexCapture": c.capture})
			r.hook(command(codexSession, path, c.cwd, "inside", c.input))
			r.nothing("the event inside")
			for _, rules := range c.covered {
				withConfig(t, r.configPath, excluding(rules...))
				r.step(path, "after")
				r.nothing(strings.Join(rules, " "))
				r.step(path, "again")
				r.nothing(strings.Join(rules, " ") + ", again")
			}
			withConfig(t, r.configPath, excluding("/other"))
			r.step(path, "out")
			if c.capture {
				r.sendsAll(path, "not covered")
			} else if r.count("POST "+hookEventsPath) == 0 {
				t.Error("the event is not sent when its folder is not covered")
			}
			withConfig(t, r.configPath, excluding("/secret"))
			r.step(path, "back")
			r.nothing("covered again")
		})
	}
}

// kept is what the marker says.
func (c *codexRelay) kept() (st struct {
	Version int      `json:"version"`
	Rules   string   `json:"rules"`
	Folders []string `json:"folders"`
	Untold  bool     `json:"untold"`
}) {
	c.t.Helper()
	raw, err := os.ReadFile(c.marker())
	if err != nil {
		c.t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		c.t.Fatal(err)
	}
	return st
}

// An event can name several folders, or mean one that cannot be told. The marker has
// those that are excluded, also of an event that comes later.
func TestTheFoldersInACodexMarker(t *testing.T) {
	r, path := markedCodex(t, excluding("/secret", "/hidden"))
	r.hook(command(codexSession, path, "/secret/x", "inside", map[string]any{"command": "ls", "workdir": "/hidden/y"}))
	r.hook(command(codexSession, path, "/work", "later", map[string]any{"command": "ls", "workdir": "/secret/z"}))
	if st := r.kept(); !slices.Equal(st.Folders, []string{"/secret/x", "/hidden/y", "/secret/z"}) || st.Untold {
		t.Errorf("marker = %+v", st)
	}
	if info, err := os.Stat(r.marker()); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("marker: %v, %v", info, err)
	}
	for _, rules := range []string{"/hidden", "/secret/z"} {
		withConfig(t, r.configPath, excluding(rules))
		r.step(path, "after")
		r.nothing(rules)
	}

	for name, c := range map[string]struct {
		input   map[string]any
		folders []string
		untold  bool
	}{
		"an address that cannot be decoded": {map[string]any{"command": "ls", "workdir": "file:x"}, []string{"file:x"}, false},
		"the folder of an environment":      {map[string]any{"command": "ls", "environment_id": "other"}, []string{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			r, path := markedCodex(t, excluding("/secret"))
			r.hook(command(codexSession, path, "/work", "inside", c.input))
			if st := r.kept(); st.Folders == nil || !slices.Equal(st.Folders, c.folders) || st.Untold != c.untold {
				t.Errorf("marker = %+v", st)
			}
			withConfig(t, r.configPath, excluding("/other"))
			before := r.kept().Rules
			r.step(path, "after")
			r.nothing("other rules")
			if st := r.kept(); st.Rules == before || st.Untold != c.untold {
				t.Errorf("marker = %+v, want it to have the new rules", st)
			}
		})
	}
}

// A folder that a line named is found again by the look through the rollout.
func TestACodexFolderThatALineNamedIsLookedForAgain(t *testing.T) {
	r, path := markedCodex(t, excluding("/secret"))
	appendText(t, path, codextest.SecretLines["workdir"])
	r.step(path, "inside")
	r.nothing("the line inside")
	if st := r.kept(); st.Folders == nil || len(st.Folders) != 0 {
		t.Errorf("marker = %+v", st)
	}
	withConfig(t, r.configPath, excluding("/secret", "/other"))
	r.step(path, "after")
	r.nothing("still covered")
	withConfig(t, r.configPath, excluding("/other"))
	r.step(path, "out")
	r.sendsAll(path, "not covered")
}

// Released versions wrote no folders.
func TestACodexMarkerOfAReleasedVersion(t *testing.T) {
	for name, rules := range map[string][]string{"the same rules": {"/secret*"}, "narrowed": {"/secret-a"}} {
		t.Run(name, func(t *testing.T) {
			r, path := markedCodex(t, excluding("/secret*"))
			r.hook(command(codexSession, path, "/secret-b", "inside", nil))
			raw, err := os.ReadFile(r.marker())
			if err != nil {
				t.Fatal(err)
			}
			var st map[string]any
			if err := json.Unmarshal(raw, &st); err != nil {
				t.Fatal(err)
			}
			raw, _ = json.Marshal(map[string]any{"version": st["version"], "rules": st["rules"]})
			if err := os.WriteFile(r.marker(), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			withConfig(t, r.configPath, excluding(rules...))
			r.step(path, "after")
			if name == "narrowed" {
				r.sendsAll(path, name)
			} else {
				r.nothing(name)
			}
		})
	}
}

// What does not say which folder it was excludes the session under all rules. One
// that cannot be read holds the event and the lines.
func TestACodexMarkerThatCannotBeUsedLetsNothingThrough(t *testing.T) {
	for name, text := range map[string]string{
		"of another version":  `{"version":2,"rules":"0123","folders":[]}`,
		"damaged":             `{"vers`,
		"empty":               ``,
		"no object":           `null`,
		"that cannot be read": `{"version":1,"rules":"0123","folders":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			r, path := markedCodex(t, excluding("/secret"))
			if err := os.WriteFile(r.marker(), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			waits := 0
			if name == "that cannot be read" {
				if runtime.GOOS == "windows" || os.Geteuid() == 0 {
					t.Skip("the file can be read whatever its mode")
				}
				if err := os.Chmod(r.marker(), 0); err != nil {
					t.Fatal(err)
				}
				waits = 2
			}
			r.step(path, "one")
			r.nothing(name)
			r.hook(codexEvent("01a29e9a-2fda-7690-8e3c-979d499c38ef", "")) // the changed files are another session's too
			if r.stored(codexSession, "") != rolloutMeta(codexSession)+codexSays("first") {
				t.Error("the hook of another session sends the lines")
			}
			r.step(path, "two")
			r.nothing(name)
			wal := filepath.Join(r.configDir, "events.wal")
			if left := fileLines(t, wal); len(left) != waits {
				t.Errorf("events.wal = %q, want %d events", left, waits)
			}
			if waits == 0 {
				return
			}
			if n := strings.Count(strings.Join(fileLines(t, r.logPath), "\n"), "nothing of the Codex session"); n != 1 {
				t.Errorf("noted %d times", n)
			}
			if err := os.Chmod(r.marker(), 0o600); err != nil {
				t.Fatal(err)
			}
			r.step(path, "three")
			r.sendsAll(path, "readable again")
			if left := fileLines(t, wal); len(left) != 0 || !strings.Contains(strings.Join(r.bodies, ""), `"one"`) {
				t.Errorf("events.wal = %q, want the events that waited sent", left)
			}
		})
	}
}

// When it cannot be kept that an event named the folder, the event waits, and says it
// to the next hooks and to the catch-up of the lines.
func TestACodexEventWaitsWhenItsFolderCannotBeKept(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the folder can be written whatever its mode")
	}
	for name, input := range map[string]map[string]any{
		"a folder":       {"command": "ls", "workdir": "/secret"},
		"an environment": {"command": "ls", "environment_id": "other"},
	} {
		t.Run(name, func(t *testing.T) {
			traces := 0
			collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { traces++ }))
			defer collector.Close()
			r, path := markedCodex(t, map[string]any{"excludePaths": []string{"/secret"}, "otelEndpoint": collector.URL})
			dir := filepath.Join(r.configDir, catchupDirName)
			wal := filepath.Join(r.configDir, "events.wal")
			waiting := func(n int) {
				t.Helper()
				if left := fileLines(t, wal); len(left) != n {
					t.Errorf("events.wal = %q, want %d events", left, n)
				}
			}
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			appendText(t, path, codexSays("inside"))
			r.hook(command(codexSession, path, "/work", "inside", input))
			r.nothing("the event inside")
			waiting(1)
			r.step(path, "after")
			r.nothing("the next hook")
			waiting(1)
			end, _ := json.Marshal(map[string]any{"hook_event_name": "SessionEnd", "session_id": codexSession, "transcript_path": path, "cwd": "/secret"})
			r.hook(string(end))
			r.nothing("the end")
			waiting(2)
			if traces != 0 {
				t.Errorf("%d traces are sent", traces)
			}
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			r.step(path, "writable")
			r.nothing("writable again")
			waiting(0)
			withConfig(t, r.configPath, excluding("/secret", "/other"))
			r.step(path, "later")
			r.nothing("other rules")
		})
	}
}

// With and without excludePaths the server gets the same of a session in no such
// folder, by the same requests, and nothing marks it.
func TestACodexSessionInNoExcludedFolderIsSentAsBefore(t *testing.T) {
	run := func(more map[string]any) (requests []string) {
		r, path := markedCodex(t, more)
		for _, text := range []string{"a", "b"} {
			r.step(path, text)
			r.sendsAll(path, text)
			requests = append(requests, r.writes()...)
		}
		if _, err := os.Stat(r.marker()); err == nil {
			t.Error("the session is marked")
		}
		return requests
	}
	if with, without := run(excluding("/secret")), run(nil); !slices.Equal(with, without) {
		t.Errorf("with excludePaths %q, without %q", with, without)
	}
}
