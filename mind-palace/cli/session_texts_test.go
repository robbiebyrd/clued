package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// engineRelay is a linked machine whose memory engine is the claude of fakeClaude.
func engineRelay(t *testing.T) (r *claudeRelay, claude string) {
	t.Helper()
	claude = fakeClaude(t)
	return newClaudeRelay(t, map[string]any{"memory": map[string]any{"engine": "claude"}}), claude
}

// called is the prompts that the fake claude got.
func called(t *testing.T, claude string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(claude, "prompt"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

// texts is the text of each memory record on the server, by id or else by kind.
func (r *claudeRelay) texts() map[string]string {
	r.t.Helper()
	docs, err := r.backing.MemoryEvents(context.Background(), session.MemoryQuery{AccountID: testAccount, Limit: 500, IncludePrivate: true})
	if err != nil {
		r.t.Fatal(err)
	}
	out := map[string]string{}
	for _, d := range docs {
		mem := d.Map("memory")
		id, _ := mem.String("id")
		if id == "" {
			id, _ = mem.String("file")
		}
		out[id], _ = mem.String("text")
	}
	return out
}

// noted puts a note of the project on the server, two days old.
func (r *claudeRelay) noted(project, id string) {
	r.t.Helper()
	at := time.Now().UTC().AddDate(0, 0, -2)
	ev := session.Doc{"hook_event_name": session.MemoryEventName, "account_id": testAccount, "created_at": at,
		"memory": session.Doc{"id": id, "kind": "memory-note", "project": project, "day": at.Format(time.DateOnly), "text": "a note that is kept, " + id, "hash": "hash-" + id, "engine": "user"}}
	if err := r.backing.InsertHookEvent(context.Background(), ev); err != nil {
		r.t.Fatal(err)
	}
}

// editing makes $VISUAL a script that changes each note, and reports whether it ran.
func editing(t *testing.T) (ran func() bool) {
	t.Helper()
	dir := t.TempDir()
	editor := writeIn(t, filepath.Join(dir, "editor"), "#!/bin/sh\ntouch '"+dir+"/ran'\nsed 's/that is kept/that is changed/' \"$1\" > \"$1.new\" && mv \"$1.new\" \"$1\"\n")
	if err := os.Chmod(editor, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", editor)
	return func() bool { _, err := os.Stat(filepath.Join(dir, "ran")); return err == nil }
}

// pattern is an answer whose one setting masks the pattern.
func pattern(slug, mask string) reposettings.Answer {
	a := repoAnswer(slug, nil)
	a.Settings["redactPatterns"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: mask, From: reposettings.FromProject}}}
	return a.WithRevision()
}

func withoutContent(slug string) reposettings.Answer {
	return repoAnswer(slug, map[string]string{"captureContent": "false"})
}

// A repository whose text is not stored takes no text from the others: a command goes by
// the one repository of its data, or refuses before an engine or an editor runs.
func TestARepositoryWithoutContentEmptiesNoOtherText(t *testing.T) {
	shop := checkout(t, shopOrigin)
	record := `{"hook_event_name":"MemorySaved","created_at":"2026-12-30T10:00:00Z","memory":{"id":"n9","kind":"memory-note","project":"/work/alpha","day":"2026-12-30","text":"imported","hash":"h9"}}`
	day := time.Now().UTC().Add(-2 * time.Hour).Format(time.DateOnly)
	for name, tc := range map[string]struct {
		args []string
		// other is the one more session of another machine that the command reads.
		other, refuses bool
	}{
		"edit --project":                         {args: []string{"memory", "edit", "--project", "/work/alpha"}},
		"edit --project, no session of it":       {args: []string{"memory", "edit", "--project", "github.com/acme/else"}, refuses: true},
		"run --all":                              {args: []string{"memory", "run", "--all"}},
		"run --all, another machine":             {args: []string{"memory", "run", "--all"}, other: true, refuses: true},
		"run --project":                          {args: []string{"memory", "run", "--project", "/work/alpha"}},
		"run --project, another machine":         {args: []string{"memory", "run", "--project", "/work/alpha"}, other: true, refuses: true},
		"run --session, another machine":         {args: []string{"memory", "run", "--session", "s-2", "--cwd", shop}, other: true, refuses: true},
		"import":                                 {args: []string{"memory", "import", writeIn(t, filepath.Join(t.TempDir(), "m.jsonl"), record+"\n")}, refuses: true},
		"digest --day":                           {args: []string{"digest", "--day", day, "--force"}},
		"digest --day, another machine":          {args: []string{"digest", "--day", day, "--force"}, other: true, refuses: true},
		"digest of a range with a stored digest": {args: []string{"digest", "--from", "2026-12-01", "--to", day, "--force"}, refuses: true},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, shop)
			ran := editing(t)
			r, claude := engineRelay(t)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			r.worked("s-1", shop, "")
			r.noted("/work/alpha", "note-1")
			r.noted("github.com/acme/else", "note-else")
			if got := runSessionConfig(t, r.configPath, "memory", "run", "--project", "/work/alpha"); got.code != 0 {
				t.Fatalf("got %+v", got)
			}
			if strings.Contains(name, "stored digest") {
				at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
				if err := r.backing.InsertHookEvent(t.Context(), session.Doc{"hook_event_name": session.MemoryEventName, "account_id": testAccount, "created_at": at,
					"memory": session.Doc{"kind": "digest", "file": "digest/2026-12-02.md", "text": "a day", "hash": "d1", "scope": "day", "from": "2026-12-02", "to": "2026-12-02"}}); err != nil {
					t.Fatal(err)
				}
			}
			r.noted("/work/alpha", "note-2") // the roll-ups are to be made again
			if tc.other {
				r.worked("s-2", shop, "another-machine")
			}
			keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
			before, asked := r.texts(), called(t, claude)
			if before["memory-day//work/alpha/"+time.Now().UTC().AddDate(0, 0, -2).Format(time.DateOnly)] == "" {
				t.Fatalf("records = %q, want a day's", before)
			}
			got := runSessionConfig(t, r.configPath, tc.args...)
			after := r.texts()
			for id, text := range after {
				if text == "" {
					t.Errorf("%s has no text", id)
				}
			}
			for id := range before {
				if _, there := after[id]; !there {
					t.Errorf("%s is gone", id)
				}
			}
			if !tc.refuses {
				if got.code != 0 {
					t.Errorf("got %+v, want it done by the settings of the one repository", got)
				}
				if tc.args[1] == "edit" && !strings.Contains(after["note-1"], "changed") {
					t.Errorf("records = %q, want the edit", after)
				}
				return
			}
			if got.code != 10 || !strings.Contains(got.stderr, "nothing was stored or sent") || !strings.Contains(got.stderr, "captureContent") {
				t.Errorf("got %+v, want a refusal that says why", got)
			}
			if tc.args[1] == "run" && !strings.Contains(got.stderr, "--cwd") {
				t.Errorf("stderr = %s, want the way out", got.stderr)
			}
			if called(t, claude) != asked || ran() || len(after) != len(before) {
				t.Errorf("the engine or the editor ran, or something was stored: %q", after)
			}
		})
	}
}

// A finished period that has its digest is answered from it, which stores nothing.
func TestAStoredDigestIsAnsweredWithoutSettings(t *testing.T) {
	startIn(t, checkout(t, shopOrigin))
	r, claude := engineRelay(t)
	keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	if err := r.backing.InsertHookEvent(t.Context(), session.Doc{"hook_event_name": session.MemoryEventName, "account_id": testAccount, "created_at": at,
		"memory": session.Doc{"kind": "digest", "file": "digest/2026-12-02.md", "text": "a day of work", "hash": "d1", "scope": "day", "from": "2026-12-02", "to": "2026-12-02"}}); err != nil {
		t.Fatal(err)
	}
	if got := runSessionConfig(t, r.configPath, "digest", "--day", "2026-12-02"); got.code != 0 || !strings.Contains(got.stdout, "a day of work") || called(t, claude) != "" {
		t.Errorf("got %+v", got)
	}
}

// The repository without a copy is asked for, and its patterns count for all of the run.
func TestARunOverTwoRepositoriesAsksForTheOneWithoutACopy(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	day := time.Now().UTC().Add(-2 * time.Hour).Format(time.DateOnly)
	for name, args := range map[string][]string{
		"run --all": {"memory", "run", "--all"}, "run --project": {"memory", "run", "--project", "/work/alpha"}, "digest": {"digest", "--day", day},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, shop)
			r, claude := engineRelay(t)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			asked := r.answers(blogSlug, patterns(blogSlug), 0)
			r.worked("s-shop", shop, "")
			r.worked("s-blog", blog, "")
			release := holdCopies(t, r.configDir) // the server cannot be asked
			got := runSessionConfig(t, r.configPath, args...)
			if got.code != 10 || called(t, claude) != "" || len(r.texts()) != 0 || !strings.Contains(got.stderr, reposettings.ErrAskLater.Error()) {
				t.Errorf("got %+v, want a refusal before the engine runs", got)
			}
			release()
			if got := runSessionConfig(t, r.configPath, args...); got.code != 0 || asked() != 1 {
				t.Errorf("got %+v after %d requests, want one", got, asked())
			}
			if prompt := called(t, claude); !strings.Contains(prompt, "please fix") || strings.Contains(prompt, customer) || strings.Contains(r.notes(), customer) {
				t.Errorf("the engine was sent %s, stored = %s; want both masked", prompt, r.notes())
			}
		})
	}
}

func TestAMemoryRunGoesByItsFolderAndThatOfTheRecord(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	startIn(t, t.TempDir())
	r, claude := engineRelay(t)
	keep(t, appFor(r.configPath), shopSlug, pattern(shopSlug, "please"), time.Now())
	keep(t, appFor(r.configPath), blogSlug, patterns(blogSlug), time.Now())
	r.worked("s-1", blog, "")
	got := runSessionConfig(t, r.configPath, "memory", "run", "--session", "s-1", "--cwd", shop)
	if prompt := called(t, claude); got.code != 0 || !strings.Contains(prompt, " fix ") || strings.Contains(prompt, "please") || strings.Contains(prompt, customer) {
		t.Errorf("got %+v, and the engine was sent %s; want it masked by both", got, prompt)
	}
}

// Its own rule for its own text.
func TestARunForARepositoryWithoutContentStoresItsNoteWithoutText(t *testing.T) {
	blog := checkout(t, blogOrigin)
	for name, args := range map[string][]string{
		"its folder": {"memory", "run", "--session", "s-1", "--cwd", blog}, "its sessions": {"memory", "run", "--all"},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, blog)
			r, _ := engineRelay(t)
			keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
			r.worked("s-1", blog, "")
			got := runSessionConfig(t, r.configPath, args...)
			if text, there := r.texts()["session-summary/s-1"]; got.code != 0 || !there || text != "" {
				t.Errorf("got %+v and %q, want a note without text", got, r.texts())
			}
		})
	}
}

// CLUED_RUN_SETTINGS only adds patterns, and counts for the text of the engine's agent alone.
func TestTheSettingsOfARunCountForWhatItsAgentWrites(t *testing.T) {
	shop := checkout(t, shopOrigin)
	startIn(t, shop)
	t.Setenv(session.NoCaptureEnv, "1")
	set := func(redacts bool, patterns ...string) {
		raw, _ := json.Marshal(map[string]any{"redactAtCapture": redacts, "captureContent": true, "captureLinks": true, "redactPatterns": append([]string{}, patterns...)})
		t.Setenv(session.RunSettingsEnv, string(raw))
	}
	t.Run("the list only grows", func(t *testing.T) {
		r := newClaudeRelay(t, map[string]any{"redactPatterns": []string{`CUSTOMER-[0-9]+`}})
		set(false, "called")
		if got := r.remember(); got.code != 0 || strings.Contains(r.notes(), customer) || strings.Contains(r.notes(), "called") {
			t.Errorf("command: %+v and %s, want it masked by both", got, r.notes())
		}
		set(false)
		_, cs, ctx := startStdioCommand(t, "session", "--config", r.configPath, "mcp")
		if text, failed := callText(t, ctx, cs, "remember", nil, map[string]any{"text": "told " + customer}); failed || strings.Contains(text, customer) {
			t.Errorf("tool: %s, want it masked", text)
		}
	})
	t.Run("another command or tool", func(t *testing.T) {
		r := newClaudeRelay(t, nil)
		set(true, `CUSTOMER-[0-9]+`)
		r.worked(claudeSession, shop, "")
		file := writeIn(t, filepath.Join(t.TempDir(), "s-import.jsonl"), lineIn(shop, "line "+customer)+"\n")
		_, cs, ctx := startStdioCommand(t, "session", "--config", r.configPath, "mcp")
		link := map[string]any{"session_id": claudeSession, "add": []any{map[string]any{"ref": "ACME-9"}}}
		// Without a copy each needs an answer that it may not ask for.
		for _, args := range [][]string{{"import", file}, {"memory", "run"}, {"links", claudeSession, "--add", "ACME-9"}} {
			if got := runSessionConfig(t, r.configPath, args...); got.code != 10 || !strings.Contains(got.stderr, session.NoCaptureEnv) {
				t.Errorf("%q = %+v, want a refusal", args, got)
			}
		}
		if text, failed := callText(t, ctx, cs, "session_links", nil, link); !failed || !strings.Contains(text, session.NoCaptureEnv) {
			t.Errorf("session_links = %s, want a refusal", text)
		}
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		if got := runSessionConfig(t, r.configPath, "import", file); got.code != 0 || !strings.Contains(r.session("s-import"), customer) {
			t.Errorf("import = %+v and %s, want it stored by the settings of the repository", got, r.session("s-import"))
		}
		if text, failed := callText(t, ctx, cs, "session_links", nil, link); failed {
			t.Errorf("session_links = %s", text)
		}
	})
}
