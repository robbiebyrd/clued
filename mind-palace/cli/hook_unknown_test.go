package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// notKnown is what clued says of a project that the server gives no answer about.
func notKnown(slug string) string {
	return "the server gave no answer about the settings of " + slug + ", and this machine has none from before; " +
		"what a session captures there goes out under the machine's own settings until the server answers"
}

const captureOwn = "capture: under the machine's own settings, "

// of runs a hook of the session id.
func (r *claudeRelay) of(id, cwd, text string) {
	r.t.Helper()
	raw, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "session_id": id, "cwd": cwd,
		"tool_name": "Bash", "tool_input": map[string]any{"command": text}})
	runRelay(r.t, r.configPath, string(raw))
}

// atStart is the lines about Clued Cloud in the report of a session start.
func (r *claudeRelay) atStart(dir, id string) string {
	r.t.Helper()
	return cloudLines(r.t, (&cloudHooks{t: r.t, path: r.configPath}).start(dir, id))
}

// says checks the lines of hook.log: one for each session, about the project slug.
func (r *claudeRelay) says(slug string, sessions ...string) {
	r.t.Helper()
	lines := r.log()
	if len(lines) != len(sessions) {
		r.t.Errorf("hook.log = %q, want %d lines", lines, len(sessions))
		return
	}
	for i, id := range sessions {
		if want := "repository settings session=" + id + ": " + notKnown(slug); !strings.HasSuffix(lines[i], want) {
			r.t.Errorf("hook.log has %q\nwant %q", lines[i], want)
		}
	}
}

// What goes out is what went out without a word before: this is about the word.
func TestARepositoryWhoseSettingsAreNotKnownSaysSo(t *testing.T) {
	shop, r := checkout(t, shopOrigin), newClaudeRelay(t, nil)
	if got := outside(t, r.configPath, shop); got != "" {
		t.Errorf("before anybody asked: %q", got)
	}
	asked := r.answers(shopSlug, reposettings.Answer{}, http.StatusInternalServerError)
	for range 2 {
		r.event("PostToolUse", shop, "for CUSTOMER-123")
	}
	if events, _ := r.eventsOf(claudeSession); strings.Count(events, "\n") != 2 || !strings.Contains(events, "for CUSTOMER-123") || strings.Contains(events, "[REDACTED") {
		t.Errorf("sent = %s, want both events as they came", events)
	}
	r.waiting(0)
	r.says(shopSlug, claudeSession)
	r.of("sid-2", shop, "more")
	r.says(shopSlug, claudeSession, "sid-2")
	if n := asked(); n != 1 {
		t.Errorf("%d requests within a minute, want 1", n)
	}

	const want = captureOwn
	if got := r.atStart(shop, "sid-2"); got != want+notKnown(shopSlug) {
		t.Errorf("at a session start: %q", got)
	}
	if got := outside(t, r.configPath, shop); got != want+notKnown(shopSlug) {
		t.Errorf("outside a hook: %q", got)
	}
	settings := func(when string, flags ...string) {
		t.Helper()
		res := repoSettings(t, r.configPath, shop, flags...)
		if res["capture"] != "under the machine's own settings" || res["capture_reason"] != notKnown(shopSlug) {
			t.Errorf("repo-settings %s: %v", when, res)
		}
	}
	unchanged(t, r.configDir, func() { settings("without a flag") })
	settings("within the minute", "--refresh")
	aMinuteLater(t, appFor(r.configPath), shopSlug)
	settings("after the minute", "--refresh")
	if n := asked(); n != 2 {
		t.Errorf("%d requests, want one more", n)
	}
	r.says(shopSlug, claudeSession, "sid-2")

	r.answers(shopSlug, repoAnswer(shopSlug, nil), 0)
	aMinuteLater(t, appFor(r.configPath), shopSlug)
	if got := r.atStart(shop, "sid-3"); got != "" {
		t.Errorf("after an answer, at a session start: %q", got)
	}
	r.of("sid-3", shop, "more")
	if got := outside(t, r.configPath, shop); got != "" {
		t.Errorf("after an answer: %q", got)
	}
	if res := repoSettings(t, r.configPath, shop); res["capture"] != nil || res["capture_reason"] != nil {
		t.Errorf("after an answer: %v", res)
	}
	r.says(shopSlug, claudeSession, "sid-2")
}

// Each of these had an answer, or is not asked about, or captures nothing.
func TestNothingIsSaidOfARepositoryThatTheServerAnsweredAbout(t *testing.T) {
	fails := func(r *claudeRelay) { r.answers(shopSlug, reposettings.Answer{}, http.StatusInternalServerError) }
	refused := func(status int, kind string) func(*testing.T, *claudeRelay, string) {
		return func(t *testing.T, r *claudeRelay, shop string) {
			r.refuses(shopSlug, status, kind)
			r.event("PostToolUse", shop, "earlier")
			later(t, r, shopSlug)
			fails(r)
		}
	}
	for name, tc := range map[string]struct {
		set  func(t *testing.T, r *claudeRelay, shop string)
		sent string // of CUSTOMER-123, "" for nothing
	}{
		"a copy has an answer": {func(t *testing.T, r *claudeRelay, _ string) {
			keep(t, appFor(r.configPath), shopSlug, masking(shopSlug, "CUSTOMER-[0-9]+", nil), time.Now().Add(-time.Hour))
			fails(r)
		}, "[REDACTED:"},
		"a server without the route": {func(*testing.T, *claudeRelay, string) {}, "CUSTOMER-123"},
		"a server without the route, which gave no answer an hour later": {func(t *testing.T, r *claudeRelay, shop string) {
			r.event("PostToolUse", shop, "earlier")
			later(t, r, shopSlug)
			fails(r)
		}, "CUSTOMER-123"},
		"a refusal, and no answer later":       {refused(http.StatusForbidden, "Forbidden"), "CUSTOMER-123"},
		"no such project, and no answer later": {refused(http.StatusNotFound, "NotFound"), "CUSTOMER-123"},
		"the machine's own excludePaths": {func(t *testing.T, r *claudeRelay, shop string) {
			fails(r)
			withConfig(t, r.configPath, excluding(shop))
		}, ""},
		"excluded, and asked about before that was": {func(t *testing.T, r *claudeRelay, shop string) {
			fails(r)
			repoSettings(t, r.configPath, shop, "--refresh")
			withConfig(t, r.configPath, excluding(shop))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			shop, r := checkout(t, shopOrigin), newClaudeRelay(t, nil)
			tc.set(t, r, shop)
			r.of("sid-2", shop, "for CUSTOMER-123")
			events, _ := r.eventsOf("sid-2")
			if (events == "") != (tc.sent == "") || !strings.Contains(events, tc.sent) {
				t.Errorf("sent = %s, want %q", events, tc.sent)
			}
			if lines := strings.Join(r.log(), "\n"); strings.Contains(lines, "gave no answer") || tc.sent != "" && lines != "" {
				t.Errorf("hook.log = %q", lines)
			}
			if got := r.atStart(shop, "sid-2"); strings.Contains(got, "capture:") {
				t.Errorf("at a session start: %q", got)
			}
			if got := outside(t, r.configPath, shop); strings.Contains(got, "capture:") {
				t.Errorf("outside a hook: %q", got)
			}
			if res := repoSettings(t, r.configPath, shop); res["capture"] != nil {
				t.Errorf("repo-settings: %v", res)
			}
		})
	}
}

// later moves the last request for slug back, so far that the next hook asks again whatever came of it.
func later(t *testing.T, r *claudeRelay, slug string) {
	t.Helper()
	c, ok := appFor(r.configPath).proc.Copies().Read(slug)
	if !ok {
		t.Fatal("there is no copy")
	}
	c.Checked = c.Checked.Add(-2 * time.Hour)
	if !c.NotFoundUntil.IsZero() {
		c.NotFoundUntil = c.NotFoundUntil.Add(-2 * time.Hour)
	}
	raw, _ := json.Marshal(c)
	writeIn(t, appFor(r.configPath).proc.Copies().Path(slug), string(raw))
}

// The data of another repository goes out in the same way, so it is said of that one too.
func TestDataOfAnotherRepositoryWhoseSettingsAreNotKnownSaysSo(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
	r.answers(shopSlug, reposettings.Answer{}, http.StatusInternalServerError)
	for i := range 2 {
		r.wait("sid-w", shop, map[string]any{"prompt": fmt.Sprint("CUSTOMER-", i)})
		r.event("PostToolUse", blog, "words")
	}
	if events, _ := r.eventsOf("sid-w"); strings.Count(events, "CUSTOMER-") != 2 {
		t.Errorf("sent = %s, want both waiting events", events)
	}
	r.says(shopSlug, claudeSession)
	if got := r.atStart(blog, claudeSession); got != "" {
		t.Errorf("the report of the other repository: %q", got)
	}
}

// Nothing records the request where no copy can be written, and the data goes out all the same.
func TestSettingsThatAreNotKnownAreSaidWhenNothingCanRecordIt(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("the mode of a folder does not stop a write")
	}
	shop, r := checkout(t, shopOrigin), newClaudeRelay(t, nil)
	dir := filepath.Join(r.configDir, "repositories")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	r.answers(shopSlug, reposettings.Answer{}, http.StatusInternalServerError)
	r.event("PostToolUse", shop, "for CUSTOMER-123")
	if events, _ := r.eventsOf(claudeSession); !strings.Contains(events, "for CUSTOMER-123") {
		t.Errorf("sent = %s, want the event", events)
	}
	if lines := r.log(); len(lines) != 2 || !strings.HasSuffix(lines[1], ": "+notKnown(shopSlug)) {
		t.Errorf("hook.log = %q, want that no copy can be written, and what goes out", lines)
	}
	if got := r.atStart(shop, claudeSession); got != captureOwn+notKnown(shopSlug) {
		t.Errorf("at a session start: %q", got)
	}
	if res := repoSettings(t, r.configPath, shop, "--refresh"); res["capture_reason"] != notKnown(shopSlug) {
		t.Errorf("repo-settings --refresh: %v", res)
	}
}
