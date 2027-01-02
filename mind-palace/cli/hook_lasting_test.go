//go:build unix

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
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

// The answer of the server is used in the call that asked, whether or not it can be kept.
func TestAnAnswerThatCannotBeKeptIsUsed(t *testing.T) {
	loosening := repoAnswer(shopSlug, map[string]string{"captureContent": "true"})
	for name, tc := range map[string]struct {
		answer reposettings.Answer
		own    map[string]any
		sent   string // what the event has of the words, "" for no event
	}{
		"a pattern":            {masking(shopSlug, `CUSTOMER-[0-9]+`, nil), nil, "words of "},
		"no content":           {withoutContent(shopSlug), nil, "no content"},
		"an excluded folder":   {excludingAnswer(shopSlug, "web"), nil, ""},
		"nothing that is set":  {repoAnswer(shopSlug, nil), nil, "words of " + customer},
		"a value that loosens": {loosening, map[string]any{"captureContent": false}, "no content"},
	} {
		for _, other := range []bool{false, true} { // the hook's own repository, or that of a line and of a waiting event
			t.Run(fmt.Sprintf("%s, another repository %v", name, other), func(t *testing.T) {
				shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
				web := filepath.Join(shop, "web")
				if err := os.Mkdir(web, 0o755); err != nil {
					t.Fatal(err)
				}
				r := newClaudeRelay(t, nil)
				if tc.own != nil {
					withConfig(t, r.configPath, tc.own)
				}
				// Nothing of the strictest settings may come in the place of the answer.
				keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
				keep(t, appFor(r.configPath), "elsewhere", masking("elsewhere", `words`, nil), time.Now())
				asked := r.answers(shopSlug, tc.answer, 0)
				from := web
				if other {
					from = blog
				}
				r.wait("sid-w", web, map[string]any{"prompt": "words of " + customer})
				r.line(web, "words of "+customer)
				writeIn(t, filepath.Join(r.configDir, hookLogName), "")
				readOnly(t, filepath.Join(r.configDir, "repositories"))
				r.event("PostToolUse", from, "words of "+customer)
				if asked() == 0 {
					t.Fatal("the server was not asked")
				}
				if other && tc.sent == "" {
					// Another repository's new folders end the call, kept answer or not.
					r.waiting(1)
					r.event("PostToolUse", from, "again")
				}
				events, _ := r.eventsOf("sid-w")
				if !other {
					own, _ := r.eventsOf(claudeSession)
					if tc.sent == "" && own != "" || tc.sent != "" && own == "" {
						t.Errorf("sent of the hook = %s, want it by the answer", own)
					}
					events += own
				}
				for what, text := range map[string]string{"events": events, "lines": r.lines()} {
					if strings.Contains(text, "REDACTED") && name != "a pattern" {
						t.Errorf("%s = %s, masked by the strictest settings", what, text)
					}
					if strings.Contains(text, customer) != strings.Contains(tc.sent, customer) || tc.sent == "" && strings.Contains(text, "words") ||
						tc.sent == "no content" && strings.Contains(text, "words") || strings.HasPrefix(tc.sent, "words") && !strings.Contains(text, "words of ") {
						t.Errorf("%s = %s, want %q of it", what, text, tc.sent)
					}
				}
				r.waiting(0)
				var of []string
				for _, line := range r.log() {
					if strings.Contains(line, "the folder repositories beside the clued config file cannot be written") {
						of = append(of, line)
					}
				}
				r.event("PostToolUse", from, "again")
				if len(of) != 1 || len(r.log()) != 1 && tc.sent != "" {
					t.Errorf("hook.log = %q, want one line for the session", r.log())
				}
			})
		}
	}
}

func TestACommandUsesAnAnswerThatCannotBeKept(t *testing.T) {
	shop := checkout(t, shopOrigin)
	startIn(t, shop)
	r := newClaudeRelay(t, nil)
	r.answers(shopSlug, masking(shopSlug, `CUSTOMER-[0-9]+`, nil), 0)
	keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
	r.worked("s-worked", shop, "")
	readOnly(t, filepath.Join(r.configDir, "repositories"))
	if got := r.remember(); got.code != 0 {
		t.Fatalf("remember = %+v", got)
	}
	// A text of several sessions goes by the strictest settings, and the answer is one of them.
	if got := runSessionConfig(t, r.configPath, "memory", "run", "--session", "s-worked", "--cwd", shop); got.code != 0 {
		t.Fatalf("memory run = %+v", got)
	}
	if notes := r.notes(); !strings.Contains(notes, "called ") || !strings.Contains(notes, "session-summary") || strings.Contains(notes, customer) {
		t.Errorf("notes = %s, want them masked", notes)
	}
}

// A git that something ended has said nothing, and the next one can.
func TestAGitThatASignalEndedWaits(t *testing.T) {
	shop := checkout(t, shopOrigin)
	r := newClaudeRelay(t, nil)
	gitThat(t, fmt.Sprintf(`case "$2" in '%s'*) kill -KILL $$;; esac; exec %%s "$@"`, shop))
	r.heldBack(1, "git was ended before it answered", func() { r.event("PostToolUse", shop, "words") })
	// Nor has one that says there is no origin, and is ended when it is asked for the top folder.
	plain := checkout(t, "")
	gitThat(t, `case "$*" in *show-toplevel*) kill -KILL $$;; esac; exec %s "$@"`)
	r.heldBack(2, "git was ended before it answered", func() { r.event("PostToolUse", plain, "words") })
}

// With no place to wait the event goes out for any reason, also one that can pass.
func TestAnEventWithNowhereToWaitGoesOut(t *testing.T) {
	shop := checkout(t, shopOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
	ev := &agenthook.Event{NativeName: "PostToolUse", Session: agenthook.Session{ID: claudeSession, CWD: shop}}
	full := fmt.Errorf("the event is lost: %w", &os.PathError{Op: "write", Path: r.configDir + "/events.wal", Err: syscall.ENOSPC})
	app := appFor(r.configPath)
	app.sess.untold = true
	if err := app.nowhereToWait(ev, full); err != nil || app.holdsBack() || !strings.Contains(fmt.Sprint(app.sessionConfig().RedactPatterns), "CUSTOMER") {
		t.Errorf("a full disk: %v, holds back %v, want the strictest settings", err, app.holdsBack())
	}
	if lines := r.log(); len(lines) != 1 || !strings.Contains(lines[0], "the write-ahead log cannot be written (no space left on device)") || strings.Contains(lines[0], r.configDir) {
		t.Errorf("hook.log = %q, want one line with the reason", lines)
	}
	damage(t, r.configPath, "repositories/"+blogSlug+".json")
	app = appFor(r.configPath)
	app.sess.untold = true
	if err := app.nowhereToWait(ev, full); err == nil || !app.holdsBack() || !strings.Contains(err.Error(), blogSlug+".json") || strings.Contains(err.Error(), r.configDir) {
		t.Errorf("a copy that cannot be read: %v, want the event lost with the reason", err)
	}
	if err := app.nowhereToWait(ev, unsafeSession(ev)); err == nil || reposettings.FileError(err) != nil {
		t.Errorf("an event that is refused: %v, want it refused", err)
	}
}

// What is left of the time differs from hook to hook, and a line that has it would be another one
// each time.
func TestATimeThatIsOverHasOneText(t *testing.T) {
	hangs := func(ctx context.Context) (int, error) { <-ctx.Done(); time.Sleep(50 * time.Millisecond); return 0, nil }
	_, one := within(t.Context(), 20*time.Millisecond, hangs)
	_, other := within(t.Context(), 19*time.Millisecond, hangs)
	if one == nil || other == nil || one.Error() != other.Error() {
		t.Errorf("%v, and %v; want the same", one, other)
	}
}
