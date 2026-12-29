package exclusion

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

const (
	theSession   = "0199aaaa-0000-7000-8000-000000000001"
	otherSession = "0199aaaa-0000-7000-8000-000000000002"
	aSubagent    = "0199aaaa-0000-7000-8000-000000000003"
)

// cleanFixture is one session of one agent that an event put into /secret, and the
// folder with its transcript and that of another session.
type cleanFixture struct {
	cfg    session.Config
	codex  bool
	folder string // of the transcripts
	own    string // the session's transcript
}

func (f *cleanFixture) marker() Marker {
	dir, rules := filepath.Join(f.cfg.Dir(), DirName), RulesHash(f.cfg.ExcludePaths)
	covers := &codex.FolderRule{Judge: func(context.Context, string) (bool, error) { return true, nil }}
	if f.codex {
		return CodexMarker(dir, theSession, rules, covers)
	}
	return Marker{Path: MarkerPath(dir, theSession), Rules: rules, Covers: covers}
}

func (f *cleanFixture) event(cwd string) session.Doc {
	doc := session.Doc{"session_id": theSession, "cwd": cwd, "clued_agent": "claude-code", "hook_event_name": "UserPromptSubmit"}
	if f.codex {
		doc["clued_agent"] = session.AgentCodex
	}
	return doc
}

func (f *cleanFixture) events() *Events {
	if f.codex {
		return NewCodexEvents(f.cfg)
	}
	return NewEvents(f.cfg)
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func rolloutFile(thread string) string {
	return "rollout-2026-01-02T10-00-00-" + thread + ".jsonl"
}

func rolloutLine(thread, sessionID string) string {
	return fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/work"}}`+"\n", thread, sessionID)
}

func newCleanFixture(t *testing.T, codex bool) *cleanFixture {
	t.Helper()
	dir := t.TempDir()
	f := &cleanFixture{codex: codex}
	f.cfg = session.Config{WalPath: filepath.Join(dir, "clued", "events.wal"), ExcludePaths: []string{"/secret"},
		ProjectsDir: filepath.Join(dir, "projects"), CodexSessionsDir: filepath.Join(dir, "codex", "sessions"), CodexCapture: true}
	if codex {
		f.folder = f.cfg.CodexSessionsDir
		f.own = filepath.Join(f.folder, "2026", "01", "02", rolloutFile(theSession))
		put(t, f.own, rolloutLine(theSession, theSession))
		put(t, filepath.Join(f.folder, "2026", "01", "03", rolloutFile(otherSession)), rolloutLine(otherSession, otherSession))
	} else {
		f.folder = f.cfg.ProjectsDir
		f.own = filepath.Join(f.folder, "-work", theSession+".jsonl")
		put(t, f.own, "{}\n")
		put(t, filepath.Join(f.folder, "-else", otherSession+".jsonl"), "{}\n")
	}
	if excluded, err := f.events().Keep(f.event("/secret")); !excluded || err != nil {
		t.Fatalf("Keep = %v, %v", excluded, err)
	}
	return f
}

func (f *cleanFixture) clean(t *testing.T) (int, error) {
	t.Helper()
	return NewCleaner(f.cfg, f.cfg.Dir()).Run(context.Background())
}

func (f *cleanFixture) aged(t *testing.T, age time.Duration) {
	t.Helper()
	at := time.Now().Add(-age)
	if err := os.Chtimes(f.marker().Path, at, at); err != nil {
		t.Fatal(err)
	}
}

// ready has every condition hold: the marker goes at the next run.
func (f *cleanFixture) ready(t *testing.T) {
	t.Helper()
	if n, err := f.clean(t); n != 0 || err != nil {
		t.Fatalf("a marker whose transcript is there: %d removed, %v", n, err)
	}
	if err := os.Remove(f.own); err != nil {
		t.Fatal(err)
	}
	f.aged(t, 31*24*time.Hour)
}

func (f *cleanFixture) there() bool {
	_, err := os.Lstat(f.marker().Path)
	return err == nil
}

func (f *cleanFixture) saved(t *testing.T) marked {
	t.Helper()
	var st marked
	raw, err := os.ReadFile(f.marker().Path)
	if err == nil {
		err = json.Unmarshal(raw, &st)
	}
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func bothAgents(t *testing.T, test func(t *testing.T, codex bool)) {
	for name, codex := range map[string]bool{"Claude Code": false, "Codex": true} {
		t.Run(name, func(t *testing.T) { test(t, codex) })
	}
}

func TestAnOldMarkerGoesWithItsLockAndNothingElse(t *testing.T) {
	bothAgents(t, func(t *testing.T, codex bool) {
		f := newCleanFixture(t, codex)
		f.ready(t)
		if st := f.saved(t); st.Seen != folderHash(f.folder) || !slices.Equal(st.Folders, []string{"/secret"}) {
			t.Errorf("the marker says %+v", st)
		}
		dir := filepath.Dir(f.marker().Path)
		others := []string{theSession + ".json", theSession + ".lock", otherSession + "-excluded.lock", "codex.lock", "codex-" + shortHash(theSession) + ".json", "x-excluded.json.1.tmp"}
		for _, name := range others {
			put(t, filepath.Join(dir, name), "{}")
		}
		if n, err := f.clean(t); n != 1 || err != nil {
			t.Fatalf("%d removed, %v", n, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		slices.Sort(others)
		if !slices.Equal(names, others) {
			t.Errorf("left are %q, want %q", names, others)
		}
	})
}

// Each case breaks one condition of a marker that would go.
func TestAnOldMarkerStaysWhen(t *testing.T) {
	unreadable := func(t *testing.T, path string) {
		if os.Geteuid() == 0 || filepath.Separator == '\\' {
			t.Skip("every file can be read")
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, info.Mode()) })
	}
	rewrite := func(t *testing.T, f *cleanFixture, change func(*marked)) {
		st := f.saved(t)
		change(&st)
		raw, _ := json.Marshal(st)
		put(t, f.marker().Path, string(raw))
		f.aged(t, 31*24*time.Hour)
	}
	link := func(t *testing.T, to, at string) {
		if err := os.Symlink(to, at); err != nil {
			t.Skip(err)
		}
	}
	const claude, codex, both = 1, 2, 3
	for _, c := range []struct {
		name   string
		agents int
		change func(t *testing.T, f *cleanFixture)
		quiet  bool // it is no reason to report
	}{
		{"the last sign was 29 days ago", both, func(t *testing.T, f *cleanFixture) { f.aged(t, 29*24*time.Hour) }, true},
		{"its time is in the future", both, func(t *testing.T, f *cleanFixture) { f.aged(t, -time.Hour) }, true},
		{"its transcript was never seen", both, func(t *testing.T, f *cleanFixture) { rewrite(t, f, func(st *marked) { st.Seen = "" }) }, true},
		{"it was seen in another folder", both, func(t *testing.T, f *cleanFixture) {
			rewrite(t, f, func(st *marked) { st.Seen = folderHash("/other") })
		}, true},
		{"the folder is another one now, with transcripts", both, func(t *testing.T, f *cleanFixture) {
			to := f.folder + "-2"
			if err := os.Rename(f.folder, to); err != nil {
				t.Fatal(err)
			}
			f.cfg.ProjectsDir, f.cfg.CodexSessionsDir = to, to
		}, true},
		{"the folder is not there", both, func(t *testing.T, f *cleanFixture) { _ = os.RemoveAll(f.folder) }, false},
		{"the folder is empty", both, func(t *testing.T, f *cleanFixture) {
			_ = os.RemoveAll(f.folder)
			_ = os.Mkdir(f.folder, 0o700)
		}, false},
		{"the folder holds no other transcript", both, func(t *testing.T, f *cleanFixture) {
			_ = os.RemoveAll(filepath.Join(f.folder, "-else"))
			_ = os.RemoveAll(filepath.Join(f.folder, "2026", "01", "03"))
		}, false},
		{"the folder cannot be read", both, func(t *testing.T, f *cleanFixture) { unreadable(t, f.folder) }, false},
		{"a folder in it cannot be read", both, func(t *testing.T, f *cleanFixture) { unreadable(t, filepath.Dir(f.own)) }, false},
		{"a folder in it is on a volume that is away", both, func(t *testing.T, f *cleanFixture) {
			link(t, filepath.Join(t.TempDir(), "away"), filepath.Join(f.folder, "-away"))
		}, false},
		{"no folder is set", both, func(t *testing.T, f *cleanFixture) { f.cfg.ProjectsDir, f.cfg.CodexSessionsDir = "", "" }, true},
		{"an event of it waits", both, func(t *testing.T, f *cleanFixture) {
			if err := wal.Append(f.cfg.WalPath, f.event("/work")); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"an event of it waits in a file of its own", both, func(t *testing.T, f *cleanFixture) {
			put(t, f.cfg.WalPath+".1.event", `{"session_id":"`+theSession+`"}`+"\n")
		}, true},
		{"a waiting event cannot be read", both, func(t *testing.T, f *cleanFixture) {
			put(t, f.cfg.WalPath+".1.event", `{"session_id":"`+otherSession+`"}`+"\n")
			unreadable(t, f.cfg.WalPath+".1.event")
		}, false},
		{"the write-ahead log cannot be read", both, func(t *testing.T, f *cleanFixture) { _ = os.Mkdir(f.cfg.WalPath, 0o700) }, false},
		{"a waiting event is being written", both, func(t *testing.T, f *cleanFixture) { put(t, f.cfg.WalPath, `{"session_i`) }, false},
		{"it is damaged", both, func(t *testing.T, f *cleanFixture) {
			raw, _ := os.ReadFile(f.marker().Path)
			put(t, f.marker().Path, string(raw[:len(raw)-1]))
			f.aged(t, 31*24*time.Hour)
		}, true},
		{"it is of another version", both, func(t *testing.T, f *cleanFixture) { rewrite(t, f, func(st *marked) { st.Version = 2 }) }, true},
		{"it cannot be read", both, func(t *testing.T, f *cleanFixture) { unreadable(t, f.marker().Path) }, true},
		{"no folder is excluded", both, nil, true},

		{"its transcript is in another project", claude, func(t *testing.T, f *cleanFixture) {
			put(t, filepath.Join(f.folder, "-moved", theSession+".jsonl"), "")
		}, true},
		{"a subagent's transcript is there", claude, func(t *testing.T, f *cleanFixture) {
			put(t, filepath.Join(f.folder, "-work", theSession, "subagents", "agent-a1.jsonl"), "{}\n")
		}, true},

		{"its rollout is in another folder", codex, func(t *testing.T, f *cleanFixture) {
			put(t, filepath.Join(f.folder, "2025", rolloutFile(theSession)), "")
		}, true},
		{"its rollout is archived", codex, func(t *testing.T, f *cleanFixture) {
			put(t, filepath.Join(filepath.Dir(f.folder), "archived_sessions", rolloutFile(theSession)), "")
		}, true},
		{"the archive cannot be listed", codex, func(t *testing.T, f *cleanFixture) {
			archive := filepath.Join(filepath.Dir(f.folder), "archived_sessions")
			_ = os.Mkdir(archive, 0o700)
			unreadable(t, archive)
		}, false},
		{"the archive is on a volume that is away", codex, func(t *testing.T, f *cleanFixture) {
			link(t, filepath.Join(t.TempDir(), "away"), filepath.Join(filepath.Dir(f.folder), "archived_sessions"))
		}, false},
		{"a subagent's rollout is there", codex, func(t *testing.T, f *cleanFixture) {
			put(t, filepath.Join(f.folder, "2026", rolloutFile(aSubagent)), rolloutLine(aSubagent, theSession))
		}, true},
		{"a rollout does not say its session", codex, func(t *testing.T, f *cleanFixture) {
			put(t, filepath.Join(f.folder, "2026", rolloutFile(aSubagent)), `{"type":"ses`)
		}, false},
		{"a rollout is compressed", codex, func(t *testing.T, f *cleanFixture) {
			put(t, filepath.Join(f.folder, "2026", rolloutFile(aSubagent)+".zst"), "")
		}, false},
		{"an archived rollout is compressed", codex, func(t *testing.T, f *cleanFixture) {
			put(t, filepath.Join(filepath.Dir(f.folder), "archived_sessions", rolloutFile(aSubagent)+".zst"), "")
		}, false},
		{"a rollout has an unknown name", codex, func(t *testing.T, f *cleanFixture) { put(t, filepath.Join(f.folder, "rollout-new.jsonl"), "") }, false},
		{"codexCapture is off", codex, func(t *testing.T, f *cleanFixture) { f.cfg.CodexCapture = false }, true},
	} {
		for agent, name := range map[int]string{claude: "Claude Code", codex: "Codex"} {
			if c.agents&agent == 0 {
				continue
			}
			t.Run(name+"/"+c.name, func(t *testing.T) {
				f := newCleanFixture(t, agent == codex)
				f.ready(t)
				if c.change == nil {
					f.cfg.ExcludePaths = nil
					if NewCleaner(f.cfg, f.cfg.Dir()) != nil {
						t.Error("there is a clean-up")
					}
					return
				}
				c.change(t, f)
				n, err := f.clean(t)
				if n != 0 || !f.there() {
					t.Errorf("%d markers went", n)
				}
				if (err == nil) != c.quiet {
					t.Errorf("the error is %v", err)
				}
				if err != nil && strings.Contains(err.Error(), filepath.Dir(f.folder)) {
					t.Errorf("the error names a path: %v", err)
				}
			})
		}
	}
}

func TestAnOldMarkerWhoseLockIsHeldStays(t *testing.T) {
	bothAgents(t, func(t *testing.T, codex bool) {
		f := newCleanFixture(t, codex)
		f.ready(t)
		release := holdLock(t, f.marker().lockPath())
		if n, err := f.clean(t); n != 0 || err != nil || !f.there() {
			t.Errorf("%d removed, %v", n, err)
		}
		release()
		if n, err := f.clean(t); n != 1 || err != nil {
			t.Errorf("%d removed after the release, %v", n, err)
		}
	})
}

// The event comes after the folders were read: the clean-up has the marker for old.
func TestAnOldMarkerThatIsWrittenDuringTheCleanUpStays(t *testing.T) {
	bothAgents(t, func(t *testing.T, codex bool) {
		for name, cwd := range map[string]string{"another folder": "/secret/more", "the same folder": "/secret", "a sign of life": "/work"} {
			t.Run(name, func(t *testing.T) {
				f := newCleanFixture(t, codex)
				f.ready(t)
				c := NewCleaner(f.cfg, f.cfg.Dir())
				c.Waiting = func(func([]byte)) error {
					_, err := f.events().Keep(f.event(cwd))
					return err
				}
				if n, err := c.Run(context.Background()); n != 0 || err != nil || !f.there() {
					t.Fatalf("%d removed, %v", n, err)
				}
				if folders := f.saved(t).Folders; cwd != "/work" && !slices.Contains(folders, cwd) {
					t.Errorf("the marker has %q", folders)
				}
			})
		}
	})
}

// Whatever the order, a marker that an event wrote or was judged by is there after it.
func TestAnOldMarkerAndAnEventAtOnce(t *testing.T) {
	bothAgents(t, func(t *testing.T, codex bool) {
		f := newCleanFixture(t, codex)
		f.ready(t)
		raw, err := os.ReadFile(f.marker().Path)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 100 {
			put(t, f.marker().Path, string(raw))
			f.aged(t, 31*24*time.Hour)
			var excluded bool
			var wg sync.WaitGroup
			wg.Go(func() { _, _ = f.clean(t) })
			wg.Go(func() {
				if i%2 == 0 {
					excluded, _ = f.marker().Excluded()
				} else {
					excluded = f.marker().Keep([]string{"/secret/more"}, false, 5*time.Second) == nil
				}
			})
			wg.Wait()
			if excluded && !f.there() {
				t.Fatalf("run %d: the event was judged as excluded, and the marker went", i)
			}
			if excluded && i%2 == 1 && !slices.Contains(f.saved(t).Folders, "/secret/more") {
				t.Fatalf("run %d: the event's folder is lost", i)
			}
		}
	})
}

func (f *cleanFixture) age(t *testing.T) time.Duration {
	t.Helper()
	info, err := os.Stat(f.marker().Path)
	if err != nil {
		t.Fatal(err)
	}
	return time.Since(info.ModTime())
}

// An event says once a day that the session goes on, whatever folder it is from. The
// hooks do so by Marker.Excluded, the daemon by Events.Keep.
func TestAnEventRenewsTheMarkerOnceADay(t *testing.T) {
	const hour = time.Hour
	bothAgents(t, func(t *testing.T, codex bool) {
		f := newCleanFixture(t, codex)
		for name, event := range map[string]func(){
			"daemon": func() { _, _ = f.events().Keep(f.event("/work")) },
			"hook":   func() { _, _ = f.marker().Excluded() },
		} {
			f.aged(t, 23*hour)
			event()
			if age := f.age(t); age < 22*hour {
				t.Errorf("%s: a marker of today was renewed", name)
			}
			f.aged(t, 25*hour)
			event()
			if age := f.age(t); age > hour {
				t.Errorf("%s: a marker of yesterday was not renewed", name)
			}
		}
		// One daemon asks again only after a day.
		events := f.events()
		_, _ = events.Keep(f.event("/work"))
		f.aged(t, 25*hour)
		_, _ = events.Keep(f.event("/work"))
		if f.age(t) < 24*hour {
			t.Error("the daemon looked at the marker for each event")
		}
		// The event of another agent is none of the session's.
		other := f.event("/work")
		other["clued_agent"] = map[bool]string{true: "claude-code", false: session.AgentCodex}[codex]
		_, _ = f.events().Keep(other)
		if f.age(t) < 24*hour {
			t.Error("an event of another agent renewed the marker")
		}
	})
}

// A marker that says nothing sound excludes for good. Its time stays, too.
func TestAnEventLeavesAMarkerThatIsNotSound(t *testing.T) {
	bothAgents(t, func(t *testing.T, codex bool) {
		for _, text := range []string{`{"version":1,"ru`, `{"version":2,"rules":"x","folders":[],"seen":"y"}`, `{"version":1}`} {
			f := newCleanFixture(t, codex)
			put(t, f.marker().Path, text)
			f.aged(t, 40*24*time.Hour)
			if excluded, err := f.marker().Excluded(); !excluded || err != nil {
				t.Errorf("%s: Excluded = %v, %v", text, excluded, err)
			}
			_, _ = f.events().Keep(f.event("/work"))
			_, _ = f.events().Keep(f.event("/secret"))
			raw, _ := os.ReadFile(f.marker().Path)
			if string(raw) != text || f.age(t) < 39*24*time.Hour {
				t.Errorf("%s: the marker is %s, %v old", text, raw, f.age(t))
			}
		}
	})
}

// releasedMarked is the content as clued 1.2.115 knows it.
type releasedMarked struct {
	Version int      `json:"version"`
	Rules   string   `json:"rules"`
	Folders []string `json:"folders"`
	Untold  bool     `json:"untold,omitempty"`
}

// An older clued takes a marker with the field for its own. When it writes the marker,
// the field is gone, and the marker stays until a transcript is seen again.
func TestAnOldMarkerThatAnOlderCluedWrote(t *testing.T) {
	bothAgents(t, func(t *testing.T, codex bool) {
		f := newCleanFixture(t, codex)
		text, err := os.ReadFile(f.own)
		if err != nil {
			t.Fatal(err)
		}
		f.ready(t)
		raw, _ := os.ReadFile(f.marker().Path)
		var old releasedMarked
		if err := json.Unmarshal(raw, &old); err != nil || old.Version != 1 || old.Rules != f.marker().Rules || !slices.Equal(old.Folders, []string{"/secret"}) {
			t.Fatalf("an older clued reads %+v, %v", old, err)
		}
		raw, _ = json.Marshal(old)
		put(t, f.marker().Path, string(raw))
		f.aged(t, 31*24*time.Hour)
		if n, err := f.clean(t); n != 0 || err != nil {
			t.Fatalf("%d removed, %v", n, err)
		}
		put(t, f.own, string(text))
		f.ready(t)
		if n, err := f.clean(t); n != 1 || err != nil {
			t.Errorf("%d removed once it was seen again, %v", n, err)
		}
	})
}

// A write of an event keeps what the clean-up saw.
func TestAnEventKeepsWhatTheCleanUpSaw(t *testing.T) {
	bothAgents(t, func(t *testing.T, codex bool) {
		f := newCleanFixture(t, codex)
		f.ready(t)
		if _, err := f.events().Keep(f.event("/secret/more")); err != nil {
			t.Fatal(err)
		}
		if st := f.saved(t); st.Seen != folderHash(f.folder) || len(st.Folders) != 2 {
			t.Errorf("the marker says %+v", st)
		}
	})
}

// A clean-up that is cut off removes nothing that it did not look through.
func TestAnOldMarkerWhenTheTimeIsOver(t *testing.T) {
	bothAgents(t, func(t *testing.T, codex bool) {
		f := newCleanFixture(t, codex)
		f.ready(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if n, err := NewCleaner(f.cfg, f.cfg.Dir()).Run(ctx); n != 0 || err == nil || !f.there() {
			t.Errorf("%d removed, %v", n, err)
		}
	})
}
func holdLock(t *testing.T, path string) (release func()) {
	t.Helper()
	release, held, err := statefile.TryLock(path)
	if held || err != nil {
		t.Fatalf("TryLock: held %v, %v", held, err)
	}
	return release
}
