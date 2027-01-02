//go:build unix

package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// closed takes the rights to the folder of the copies away, as when another user made it.
func closed(t *testing.T, r *claudeRelay, mode os.FileMode) (open func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the mode of a folder does not stop a look")
	}
	dir := filepath.Join(r.configDir, "repositories")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	set := func(mode os.FileMode) {
		if err := os.Chmod(dir, mode); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { set(0o700) })
	set(mode)
	return func() { set(0o700) }
}

// namesTheFolder fails the test unless text says that the folder of the copies cannot be
// read and what ends that, and names no file in it.
func (r *claudeRelay) namesTheFolder(where, text string) {
	r.t.Helper()
	if !strings.Contains(text, "the folder repositories cannot be read") || !strings.Contains(text, "make the folder this user's again") ||
		strings.Contains(text, ".json") || strings.Contains(text, "remove the file") || strings.Contains(text, r.configDir) {
		r.t.Errorf("%s = %s\nwant the folder by its name, and what ends it", where, text)
	}
}

// Copies that mask can be in a folder that cannot be read, so the data waits, and what is said
// is true of a folder.
func TestAFolderOfCopiesThatCannotBeReadMakesTheDataWait(t *testing.T) {
	for name, tc := range map[string]struct {
		mode  os.FileMode
		first bool // no number of a fetch is there yet
	}{
		"not listed":                     {mode: 0o000},
		"listed, and no file in it read": {mode: 0o400},
		"not listed, at the first fetch": {first: true},
	} {
		t.Run(name, func(t *testing.T) {
			shop := checkout(t, shopOrigin)
			startIn(t, shop)
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), blogSlug, masking(blogSlug, `CUSTOMER-[0-9]+`, nil), time.Now())
			if tc.first {
				if err := os.Remove(filepath.Join(r.configDir, "repositories.seq")); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			r.answers(shopSlug, reposettings.Answer{}, http.StatusNotFound) // a server without the route
			open := closed(t, r, tc.mode)
			for n := range 2 {
				r.event("PostToolUse", shop, "words")
				r.waiting(n + 1)
				if events, _ := r.eventsOf(claudeSession); events != "" {
					t.Errorf("sent = %s, want nothing", events)
				}
				lines := r.log()
				if len(lines) != 1 || !strings.Contains(lines[0], "; the capture waits until then") {
					t.Fatalf("hook.log = %q, want one line for the session", lines)
				}
				r.namesTheFolder("hook.log", lines[0])
			}
			got := r.remember()
			if got.code != 10 || !strings.Contains(got.stderr, "nothing was stored or sent: ") {
				t.Errorf("remember = %+v, want it to refuse", got)
			}
			r.namesTheFolder("the command's message", got.stderr)
			for _, args := range [][]string{{"repo-settings"}, {"repo-settings", "--refresh"}} {
				if got = runSessionConfig(t, r.configPath, args...); got.code != 0 {
					t.Errorf("%v = %+v", args, got)
				}
				r.namesTheFolder(strings.Join(args, " "), got.stdout)
			}

			open()
			r.event("PostToolUse", shop, "ls")
			r.waiting(0)
			if events, _ := r.eventsOf(claudeSession); strings.Count(events, "\n") != 3 {
				t.Errorf("sent = %s, want all three events", events)
			}
		})
	}
}

// What nothing tells the repository of needs all copies.
func TestAFolderOfCopiesThatCannotBeReadHoldsTheStrictestSettingsBack(t *testing.T) {
	r := newClaudeRelay(t, nil)
	closed(t, r, 0)
	r.event("PostToolUse", filepath.Join(t.TempDir(), "gone"), "words")
	r.waiting(1)
	r.namesTheFolder("hook.log", strings.Join(r.log(), "\n"))
}

// An answer in hand is used (J1), whatever else can be in the folder.
func TestAnAnswerIsUsedWhenTheFolderOfCopiesCannotBeRead(t *testing.T) {
	shop := checkout(t, shopOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
	r.answers(shopSlug, masking(shopSlug, `CUSTOMER-[0-9]+`, nil), 0)
	closed(t, r, 0)
	r.event("PostToolUse", shop, "words of "+customer)
	r.waiting(0)
	if events, _ := r.eventsOf(claudeSession); !strings.Contains(events, "words of ") || strings.Contains(events, customer) {
		t.Errorf("sent = %s, want it by the answer", events)
	}
	if lines := r.log(); len(lines) != 1 || !strings.Contains(lines[0], "the folder repositories beside the clued config file cannot be written") {
		t.Errorf("hook.log = %q, want one line: the answer is not kept", lines)
	}
}
