//go:build unix

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// lasting are the reasons that no later hook ends by itself, each for the checkout shop.
var lasting = map[string]struct {
	set func(t *testing.T, r *claudeRelay, shop string)
	// says is why, and ends what ends it.
	says, ends string
}{
	"no git": {func(t *testing.T, _ *claudeRelay, _ string) { t.Setenv("PATH", t.TempDir()) },
		"git cannot be started", "PATH"},
	"git refuses the owner": {func(t *testing.T, _ *claudeRelay, shop string) {
		gitThat(t, fmt.Sprintf(`case "$2" in '%s'*) printf 'fatal: detected dubious ownership in repository\nTo add an exception for this directory, call:\n\n\tgit config --global --add safe.directory %s\n' >&2; exit 128;; esac; exec %%s "$@"`, shop, shop))
	}, "git refuses the owner of the folder", "git config --global --add safe.directory …/"},
	"git does not accept the .git": {func(t *testing.T, _ *claudeRelay, shop string) {
		gitThat(t, fmt.Sprintf(`case "$2" in '%s'*) echo 'fatal: not a git repository' >&2; exit 128;; esac; exec %%s "$@"`, shop))
	}, "git does not name the repository of the folder", ""},
	"git fails on the origin": {func(t *testing.T, _ *claudeRelay, shop string) {
		gitThat(t, fmt.Sprintf(`case "$2" in '%s'*) case "$3" in remote) echo 'usage: git remote' >&2; exit 129;; esac;; esac; exec %%s "$@"`, shop))
	}, "git does not say whether the repository has an origin", ""},
	"the config folder cannot be written": {func(t *testing.T, r *claudeRelay, _ string) { readOnly(t, r.configDir) },
		"the folder of the clued config file cannot be written", "once it can be written"},
}

// readOnly lets nobody write into dir and the folders in it. hook.log, when it is there, can be.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the mode of a folder does not stop a write")
	}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
			err = os.Chmod(path, 0o500)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The data of a folder whose repository can not be told goes out under the strictest settings
// that are known, as v1.2.121 sent it where there are none.
func TestALastingReasonDoesNotStopTheCapture(t *testing.T) {
	for name, state := range lasting {
		for known, tc := range map[string]struct {
			keep func(t *testing.T, r *claudeRelay, shop, blog string)
			sent string // what the event has of the words, "" for no event
		}{
			"no copy": {func(*testing.T, *claudeRelay, string, string) {}, "words of CUSTOMER-123"},
			"a copy of another repository masks": {func(t *testing.T, r *claudeRelay, _, _ string) {
				keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now().Add(-48*time.Hour))
			}, "words of "},
			"a copy of another repository leaves content out": {func(t *testing.T, r *claudeRelay, _, _ string) {
				keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
			}, "no content"},
			"a copy of another repository excludes the folder": {func(t *testing.T, r *claudeRelay, shop, blog string) {
				a := repoAnswer(blogSlug, nil)
				a.Settings["excludePaths"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: shop, From: reposettings.FromPolicy}}}
				keep(t, appFor(r.configPath), blogSlug, a.WithRevision(), time.Now())
				hookIn(t, r.configPath, blog)
			}, ""},
		} {
			t.Run(name+", "+known, func(t *testing.T) {
				shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
				r := newClaudeRelay(t, nil)
				tc.keep(t, r, shop, blog)
				r.wait("sid-w", shop, map[string]any{"prompt": "words of " + customer})
				state.set(t, r, shop)
				r.line(shop, "words of "+customer)
				r.event("PostToolUse", shop, "words of "+customer)
				sessions := []string{claudeSession, "sid-w"}
				if name == "the config folder cannot be written" {
					sessions = sessions[:1] // no replay can take anything out of the log there, in no version
				}
				for _, id := range sessions {
					events, _ := r.eventsOf(id)
					switch {
					case tc.sent == "":
						if events != "" {
							t.Errorf("sent of %s = %s, want nothing of an excluded folder", id, events)
						}
					case events == "":
						t.Errorf("nothing of %s was sent; hook.log = %q", id, r.log())
					case tc.sent == "no content":
						if strings.Contains(events, "words of") {
							t.Errorf("sent of %s = %s, want it without content", id, events)
						}
					case !strings.Contains(events, tc.sent) || strings.Contains(events, customer) != strings.Contains(tc.sent, customer):
						t.Errorf("sent of %s = %s, want %q", id, events, tc.sent)
					}
				}
				lines := r.lines()
				if name == "the config folder cannot be written" {
					return // the capture of the lines keeps its place there, in every version
				}
				if lines == "" && strings.HasPrefix(tc.sent, "words") || strings.Contains(lines, customer) != strings.Contains(tc.sent, customer) || !strings.HasPrefix(tc.sent, "words") && strings.Contains(lines, "words") {
					t.Errorf("lines = %s, want them by the same settings", lines)
				}
				r.waiting(0)
			})
		}
	}
}

// The line says what ends it, once.
func TestALastingReasonIsOneLineForASession(t *testing.T) {
	for name, state := range lasting {
		t.Run(name, func(t *testing.T) {
			shop := checkout(t, shopOrigin)
			r := newClaudeRelay(t, nil)
			// There is a log already, as in a folder that could be written before.
			writeIn(t, filepath.Join(r.configDir, hookLogName), "")
			state.set(t, r, shop)
			waited := func(event string) {
				raw, _ := json.Marshal(map[string]any{"hook_event_name": event, "source": "startup", "session_id": claudeSession, "cwd": shop, "transcript_path": r.transcript})
				hookRun(t, string(raw), "--config", r.configPath)
			}
			waited("SessionStart")
			r.event("SessionStart", shop, "")
			for range 2 {
				waited("PreToolUse")
				r.event("PostToolUse", shop, "ls")
			}
			var of []string
			for _, line := range r.log() {
				if strings.Contains(line, "repository settings") {
					of = append(of, line)
				}
			}
			if len(of) != 1 || !strings.Contains(of[0], state.says) || !strings.Contains(of[0], state.ends) || !strings.Contains(of[0], "strictest settings") {
				t.Errorf("hook.log = %q, want one line with the reason and what ends it", r.log())
			}
			for _, secret := range []string{filepath.Dir(shop), r.configDir} {
				if strings.Contains(strings.Join(of, ""), secret) {
					t.Errorf("hook.log = %q holds the path %s", of, secret)
				}
			}
		})
	}
}

// An agent starts the hooks of one event at the same time.
func TestHooksAtTheSameTimeSayItOnce(t *testing.T) {
	log := hookLog{path: filepath.Join(t.TempDir(), "config", "hook.log")}
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() { log.writeOnce("the same") })
	}
	all.Wait()
	if lines := fileLines(t, log.path); len(lines) != 1 {
		t.Errorf("hook.log = %q, want one line", lines)
	}
}

// Where the strictest settings cannot be told either, the data waits for the file to go.
func TestALastingReasonWaitsForACopyThatCannotBeRead(t *testing.T) {
	for name, state := range lasting {
		if name == "the config folder cannot be written" {
			continue // there is no place to wait in
		}
		for _, file := range []string{"repositories/" + blogSlug + ".json", foldersFile} {
			t.Run(name+", "+file, func(t *testing.T) {
				shop := checkout(t, shopOrigin)
				r := newClaudeRelay(t, nil)
				keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
				damage(t, r.configPath, filepath.FromSlash(file))
				state.set(t, r, shop)
				r.heldBack(1, file+" ", func() { r.event("PostToolUse", shop, "words") })
			})
		}
	}
}

// A git that hangs can answer the next hook. Only where the event has no place to wait it is
// sent, rather than lost.
func TestATimeoutOfGitStillWaits(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for _, writable := range []bool{true, false} {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
		if !writable {
			readOnly(t, r.configDir)
		}
		back := gitThat(t, gitHangs)
		if writable {
			r.heldBack(1, "git did not answer in time", func() { r.event("PostToolUse", shop, "words") })
		} else {
			r.event("PostToolUse", shop, customer)
			r.sentMasked("without a write-ahead log", claudeSession, 1, customer)
		}
		back()
	}
}

// A command goes where the hook's data goes.
func TestACommandStoresForALastingReason(t *testing.T) {
	for name, state := range lasting {
		t.Run(name, func(t *testing.T) {
			shop := checkout(t, shopOrigin)
			startIn(t, shop)
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
			state.set(t, r, shop)
			if got := r.remember(); got.code != 0 {
				t.Fatalf("remember = %+v, want it to store", got)
			}
			if notes := r.notes(); !strings.Contains(notes, "called ") || strings.Contains(notes, customer) {
				t.Errorf("notes = %s, want them masked", notes)
			}
		})
	}
}
