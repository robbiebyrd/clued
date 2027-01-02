package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// blobs is the names of the session's blobs on the server.
func (r *claudeRelay) blobs() []string {
	r.t.Helper()
	docs, err := r.backing.Blobs(context.Background(), testAccount, claudeSession)
	if err != nil {
		r.t.Fatal(err)
	}
	names := []string{}
	for _, d := range docs {
		name, _ := d.String("name")
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (r *claudeRelay) wantBlobs(where string, want ...string) {
	r.t.Helper()
	if got := r.blobs(); !slices.Equal(got, append([]string{}, want...)) {
		r.t.Errorf("%s: the server has the blobs %q, want %q", where, got, want)
	}
}

// result writes a tool result of the session that lines of a tool call in cwd refer to.
func (r *claudeRelay) result(cwd, id, content string) {
	r.t.Helper()
	for _, line := range []map[string]any{
		{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id}}}},
		{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id}}}},
	} {
		line["cwd"] = cwd
		raw, _ := json.Marshal(line)
		appendLine(r.t, r.transcript, string(raw))
	}
	r.file(filepath.Join(filepath.Dir(r.transcript), claudeSession, "tool-results", id+".txt"), content)
}

func (r *claudeRelay) file(path, content string) {
	r.t.Helper()
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil {
		err = os.WriteFile(path, []byte(content), 0o600)
	}
	if err != nil {
		r.t.Fatal(err)
	}
}

// settled writes a tool result that is a minute old, which waits no more for a line that
// names it.
func (r *claudeRelay) settled(name, content string) {
	r.t.Helper()
	path := filepath.Join(filepath.Dir(r.transcript), claudeSession, "tool-results", name)
	r.file(path, content)
	at := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, at, at); err != nil {
		r.t.Fatal(err)
	}
}

// spied has the server note what any request holds of text.
func (r *claudeRelay) spied(text string) (seen func() bool) {
	found, before := false, r.srv.answer
	r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
		raw := new(bytes.Buffer)
		_, _ = raw.ReadFrom(req.Body)
		if strings.Contains(raw.String(), text) {
			r.srv.mu.Lock()
			found = true
			r.srv.mu.Unlock()
		}
		req.Body = http.NoBody
		if raw.Len() > 0 {
			req.Body = readCloser{raw}
		}
		return before != nil && before(w, req)
	}
	return func() bool {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		return found
	}
}

type readCloser struct{ *bytes.Buffer }

func (readCloser) Close() error { return nil }

// The files of a session are the largest part of its content.
func TestAFileOfATurnInAnotherRepositoryKeepsItsSettings(t *testing.T) {
	const words, backup = "the words of a file", "0123456789abcdef@v1"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	relay := func(t *testing.T, captureContent string) *claudeRelay {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, map[string]string{"captureContent": captureContent}), time.Now())
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		r.result(shop, "toolu_a", "of the hook's own repository")
		r.result(blog, "toolu_b", words)
		appendLine(t, r.transcript, `{"type":"file-history-snapshot","snapshot":{"trackedFileBackups":{"/f":{"backupFileName":"`+backup+`"}}}}`)
		r.line(shop, "after")
		r.file(filepath.Join(filepath.Dir(r.configDir), "history", claudeSession, backup), words)
		r.file(filepath.Join(filepath.Dir(r.subagent), "agent-a1.meta.json"), `{"description":"`+words+`"}`)
		r.file(r.subagent, lineIn(blog, "x")+"\n")
		return r
	}
	all := []string{backup, "agent-a1.meta.json", "toolu_a.txt", "toolu_b.txt"}
	t.Run("without content", func(t *testing.T) {
		r := relay(t, "false")
		seen := r.spied(words)
		for range 2 {
			r.event("PostToolUse", shop, "ls")
			r.wantBlobs("a hook in the other one", "toolu_a.txt")
		}
		if seen() {
			t.Error("the content reached the server")
		}
		if lines := r.log(); len(lines) != 0 {
			t.Errorf("hook.log = %q", lines)
		}
	})
	t.Run("with content", func(t *testing.T) {
		r := relay(t, "true")
		r.event("PostToolUse", shop, "ls")
		r.wantBlobs("a hook in the other one", all...)
	})
	t.Run("git does not answer there", func(t *testing.T) {
		r := relay(t, "true")
		seen := r.spied(words)
		back := gitThat(t, gitHangsIn(blog))
		r.event("PostToolUse", shop, "ls")
		if seen() {
			t.Error("the content did not wait")
		}
		back()
		r.event("PostToolUse", shop, "ls")
		r.wantBlobs("the next call", all...)
	})
	t.Run("a file that no line names", func(t *testing.T) {
		r := relay(t, "false")
		seen := r.spied("a picture")
		r.settled("image-1.png", "a picture")
		r.event("PostToolUse", shop, "ls")
		if seen() {
			t.Error("the content reached the server by the settings of the hook's own repository")
		}
	})
}

// A hook can run after a file is written and before the line that names it.
func TestAFileThatIsThereBeforeItsLineWaitsForIt(t *testing.T) {
	const words = "the words of a file"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	line := func(cwd string, more map[string]any) string {
		more["cwd"] = cwd
		raw, _ := json.Marshal(more)
		return string(raw)
	}
	call := func(cwd string) string {
		return line(cwd, map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": "toolu_b"}}}})
	}
	result := func(cwd string) string {
		return line(cwd, map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_b"}}}})
	}
	saved := func(cwd string) string {
		return line(cwd, map[string]any{"type": "user", "text": "saved to: /p/tool-results/res.txt"})
	}
	relay := func(t *testing.T) *claudeRelay {
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, map[string]string{"captureContent": "false"}), time.Now())
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		return r
	}
	for name, tc := range map[string]struct{ file, before, subagent, main string }{
		"the result of a call":   {"tool-results/toolu_b.txt", call(shop), "", result(blog)},
		"another tool result":    {"tool-results/res.txt", "", "", saved(blog)},
		"the file of a subagent": {"subagents/agent-a1.meta.json", "", lineIn(blog, "x"), lineIn(shop, "y")},
	} {
		t.Run(name, func(t *testing.T) {
			r := relay(t)
			seen := r.spied(words)
			r.line(shop, "first")
			if tc.before != "" {
				appendLine(t, r.transcript, tc.before)
			}
			r.file(filepath.Join(filepath.Dir(r.transcript), claudeSession, filepath.FromSlash(tc.file)), words)
			r.event("PostToolUse", shop, "ls")
			appendLine(t, r.transcript, tc.main)
			if tc.subagent != "" {
				r.file(r.subagent, tc.subagent+"\n")
			}
			for range 2 {
				r.event("PostToolUse", shop, "ls")
			}
			if seen() || len(r.blobs()) != 0 {
				t.Errorf("the content reached the server by the settings of the hook's own repository; blobs %q", r.blobs())
			}
		})
	}
	t.Run("a session that came back", func(t *testing.T) {
		r := relay(t)
		r.line(blog, "elsewhere")
		r.line(shop, "back")
		r.file(filepath.Join(filepath.Dir(r.transcript), claudeSession, "tool-results", "res.txt"), words)
		r.event("PostToolUse", shop, "ls")
		r.wantBlobs("before the line")
		appendLine(t, r.transcript, saved(shop))
		r.event("PostToolUse", shop, "ls")
		r.wantBlobs("after it", "res.txt")
		if lines := r.log(); len(lines) != 0 {
			t.Errorf("hook.log = %q", lines)
		}
	})
}

// What was sent before the change is noticed went out by the login the call began with.
func TestAChangedLoginEndsTheRestOfTheCall(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	if err := os.WriteFile(filepath.Join(shop, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.email=a@example.com", "-c", "user.name=a", "commit", "-qm", "one"}} {
		if out, err := osexec.Command("git", append([]string{"-C", shop}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}
	for name, inSubagent := range map[string]bool{"noticed at a line of the session": false, "noticed at a line of a subagent": true} {
		for _, changes := range []bool{true, false} {
			t.Run(name+map[bool]string{true: "", false: ", without a change"}[changes], func(t *testing.T) {
				traces := 0
				collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { traces++ }))
				defer collector.Close()
				r := newClaudeRelay(t, map[string]any{"otelEndpoint": collector.URL, "codeSync": true})
				r.answers(blogSlug, repoAnswer(blogSlug, nil), 0)
				answer := r.srv.answer
				r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
					if req.URL.Path == reposettings.Path(blogSlug) && changes {
						withConfig(t, r.configPath, map[string]any{"serverToken": "another-login"})
					}
					return answer(w, req)
				}
				keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
				r.result(shop, "toolu_a", "x")
				if inSubagent {
					r.file(r.subagent, lineIn(blog, "line b")+"\n")
				} else {
					r.line(blog, "line b")
					r.line(shop, "line c")
				}
				r.wait("sid-d", shop, map[string]any{"prompt": "waits"})
				r.event("SessionEnd", shop, "")
				code := slices.ContainsFunc(r.requests(), func(s string) bool { return strings.Contains(s, "/code/") })
				if !changes {
					if r.waiting(0); traces != 1 || !code || len(r.blobs()) != 1 {
						t.Errorf("%d traces, code sync %v, blobs %q; want all of it", traces, code, r.blobs())
					}
					return
				}
				if traces != 0 || code {
					t.Errorf("%d traces were sent, code sync %v; want none", traces, code)
				}
				r.wantBlobs("after the change")
				r.waiting(1)
				if got := r.lines(); strings.Contains(got, "line b") || strings.Contains(got, "line c") {
					t.Errorf("lines = %q, want none from the change on", got)
				}

				withConfig(t, r.configPath, map[string]any{"serverToken": relayToken}) // the one that the server takes
				changes = false
				r.event("SessionEnd", shop, "")
				r.waiting(0)
				r.wantBlobs("the next call", "toolu_a.txt")
				code = slices.ContainsFunc(r.requests(), func(s string) bool { return strings.Contains(s, "/code/") })
				if traces != 1 || !code {
					t.Errorf("the next call: %d traces, code sync %v; want both", traces, code)
				}
			})
		}
	}
}

// The login is looked at before git is asked for the repository, and its settings are read
// after that.
func TestALoginThatChangesBeforeTheSettingsAreReadHoldsTheDataBack(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	r := newClaudeRelay(t, nil)
	for _, slug := range []string{shopSlug, blogSlug} {
		keep(t, appFor(r.configPath), slug, repoAnswer(slug, nil), time.Now())
	}
	before, err := os.ReadFile(r.configPath)
	if err != nil {
		t.Fatal(err)
	}
	after := filepath.Join(t.TempDir(), "config.json")
	r.file(after, strings.Replace(string(before), relayToken, "another-login", 1))
	r.wait("sid-b", blog, map[string]any{"prompt": "waits"})
	back := gitThat(t, "case \"$2\" in '"+blog+"'*) cp '"+after+"' '"+r.configPath+"';; esac; exec %s \"$@\"")
	r.event("PostToolUse", shop, "ls")
	r.waiting(1)
	if events, _ := r.eventsOf("sid-b"); events != "" {
		t.Errorf("sent = %s, want it to wait", events)
	}
	if lines := r.log(); len(lines) != 1 || !strings.Contains(lines[0], repocall.ErrLoginChanged.Error()) {
		t.Errorf("hook.log = %q, want one line with the login", lines)
	}
	back()
	r.file(r.configPath, string(before))
	r.event("PostToolUse", shop, "ls")
	r.waiting(0)
}

// A file that no line names can be sent long after the lines of its folder.
func TestAFileThatIsLateDoesNotGoByTheLinesOfTheCall(t *testing.T) {
	const words = "a picture of the other repository"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	for name, between := range map[string]int{"the next call": 0, "the call after it": 1} {
		t.Run(name, func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			away := true
			r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
				if !away || !strings.HasSuffix(req.URL.Path, "/blobs") {
					return false
				}
				w.WriteHeader(http.StatusInternalServerError)
				return true
			}
			r.settled("image-1.png", words)
			r.step(blog, "b")
			for range between {
				r.step(shop, "a")
			}
			away = false
			seen := r.spied(words)
			keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, map[string]string{"captureContent": "false"}), time.Now())
			r.step(shop, "a")
			if seen() {
				t.Error("the content reached the server by the settings of the hook's own repository")
			}
		})
	}
}

// What waited for a line when the session ended goes out with its last hook, and not before.
func TestTheLastHookOfASessionSendsTheFilesThatWaited(t *testing.T) {
	const words = "the words of a file"
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	relay := func(t *testing.T, more map[string]any) *claudeRelay {
		r := newClaudeRelay(t, more)
		keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, map[string]string{"captureContent": "false"}), time.Now())
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		return r
	}
	files := func(r *claudeRelay) {
		for _, name := range []string{"hook-output-1.txt", "toolu_01ABCdef.txt"} {
			r.file(filepath.Join(filepath.Dir(r.transcript), claudeSession, "tool-results", name), words)
		}
	}
	t.Run("a session that stayed", func(t *testing.T) {
		r := relay(t, nil)
		r.line(shop, "first")
		files(r)
		for _, name := range []string{"SessionStart", "PostToolUse", "Stop"} {
			r.event(name, shop, "ls")
			r.wantBlobs("at a " + name)
		}
		r.event("SessionEnd", shop, "")
		r.wantBlobs("at its end", "hook-output-1.txt", "toolu_01ABCdef.txt")
	})
	t.Run("one that moved", func(t *testing.T) {
		r := relay(t, nil)
		seen := r.spied(words)
		r.line(blog, "elsewhere")
		r.line(shop, "back")
		files(r)
		r.event("SessionEnd", shop, "")
		if seen() {
			t.Error("the content reached the server, though one of its repositories stores none")
		}
	})
	t.Run("one that was in an excluded folder", func(t *testing.T) {
		r := relay(t, excluding(blog))
		seen := r.spied(words)
		r.line(blog, "elsewhere")
		r.line(shop, "back")
		files(r)
		r.event("SessionEnd", shop, "")
		if seen() || len(r.blobs()) != 0 {
			t.Errorf("the server has the blobs %q, want none", r.blobs())
		}
	})
}
