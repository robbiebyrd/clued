package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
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
	editor := writeIn(t, filepath.Join(dir, "editor"), "#!/bin/sh\ntouch '"+dir+"/ran'\nsed 's/that is kept/that is changed for "+customer+"/' \"$1\" > \"$1.new\" && mv \"$1.new\" \"$1\"\n")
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

const shopKey, blogKey = "github.com/acme/shop", "github.com/acme/blog"

// A repository whose text is not stored takes no text from the others: the text of a
// project goes by a folder of that project, whatever folder a session of it ended in, or
// the command refuses before an engine or an editor runs.
func TestARepositoryWithoutContentEmptiesNoOtherText(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	record := `{"hook_event_name":"MemorySaved","created_at":"2026-12-30T10:00:00Z","memory":{"id":"n9","kind":"memory-note","project":"` + shopKey + `","day":"2026-12-30","text":"imported","hash":"h9"}}`
	day := time.Now().UTC().Add(-2 * time.Hour).Format(time.DateOnly)
	imports := []string{"memory", "import", writeIn(t, filepath.Join(t.TempDir(), "m.jsonl"), record+"\n")}
	commands := map[string][]string{
		"edit --project": {"memory", "edit", "--project", shopKey}, "run --project": {"memory", "run", "--project", shopKey}, "run --all": {"memory", "run", "--all"},
		"run --session": {"memory", "run", "--session", "s-2"}, "run --session, its hook": {"memory", "run", "--session", "s-2", "--cwd", blog},
		"digest --day": {"digest", "--day", day, "--force"},
	}
	type one struct {
		args []string
		// first and last are the folders of the sessions of shop, "" for none, and host the
		// machine of the last.
		first, last, host string
		refuses           bool
		names             string // what the refusal names
	}
	cases := map[string]one{
		"edit, a project without a session":      {args: []string{"memory", "edit", "--project", "github.com/acme/else"}, first: shop, last: shop, refuses: true, names: "github.com/acme/else"},
		"import":                                 {args: imports, first: shop, last: shop, refuses: true, names: "import"},
		"digest of a range with a stored digest": {args: []string{"digest", "--from", "2026-12-01", "--to", day, "--force"}, first: shop, last: shop, refuses: true, names: "stored digest"},
		"run --session --cwd of the project":     {args: []string{"memory", "run", "--session", "s-2", "--cwd", shop}, last: blog},
	}
	for name, args := range commands {
		cases[name] = one{args: args, first: shop, last: shop}
		cases[name+", ended in another repository"] = one{args: args, first: shop, last: blog}
		cases[name+", all ended in another repository"] = one{args: args, last: blog, refuses: true, names: shopKey}
		cases[name+", ended on another machine"] = one{args: args, first: shop, last: shop, host: "another-machine"}
		cases[name+", all on another machine"] = one{args: args, last: shop, host: "another-machine", refuses: true, names: shopKey}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			startIn(t, shop)
			ran := editing(t)
			r, claude := engineRelay(t)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			if tc.first != "" {
				r.workedOn(shopOrigin, "s-1", tc.first, "")
			}
			r.noted(shopKey, "note-1")
			r.noted("github.com/acme/else", "note-else")
			if got := runSessionConfig(t, r.configPath, "memory", "run", "--cwd", shop); got.code != 0 {
				t.Fatalf("got %+v", got)
			}
			if strings.Contains(name, "stored digest") {
				at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
				if err := r.backing.InsertHookEvent(t.Context(), session.Doc{"hook_event_name": session.MemoryEventName, "account_id": testAccount, "created_at": at,
					"memory": session.Doc{"kind": "digest", "file": "digest/2026-12-02.md", "text": "a day", "hash": "d1", "scope": "day", "from": "2026-12-02", "to": "2026-12-02"}}); err != nil {
					t.Fatal(err)
				}
			}
			r.noted(shopKey, "note-2") // the roll-ups are to be made again
			r.workedOn(shopOrigin, "s-2", tc.last, tc.host)
			keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
			startIn(t, t.TempDir())
			before, asked := r.texts(), called(t, claude)
			rollup := "memory-day/" + shopKey + "/" + time.Now().UTC().AddDate(0, 0, -2).Format(time.DateOnly)
			if before[rollup] == "" {
				t.Fatalf("records = %q, want a day's", before)
			}
			was := r.notes()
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
				if got.code != 0 || r.notes() == was {
					t.Errorf("got %+v, want it done", got)
				}
				if tc.args[1] == "edit" && !strings.Contains(after["note-1"], "changed") {
					t.Errorf("records = %q, want the edit", after)
				}
				return
			}
			if got.code != 10 || !strings.Contains(got.stderr, "nothing was stored or sent") || !strings.Contains(got.stderr, "captureContent") || !strings.Contains(got.stderr, tc.names) {
				t.Errorf("got %+v, want a refusal that says why", got)
			}
			if way := tc.args[0] == "memory" && tc.args[1] != "import"; strings.Contains(got.stderr, "--cwd") != way {
				t.Errorf("stderr = %s, want a way out: %v", got.stderr, way)
			}
			if called(t, claude) != asked || ran() || r.notes() != was {
				t.Errorf("the engine or the editor ran, or something was stored: %q", after)
			}
		})
	}
}

// The patterns of a repository mask the text of its project also when the session ended in
// a folder that they do not apply in.
func TestThePatternsOfAllRepositoriesMaskEachText(t *testing.T) {
	shop, plain := checkout(t, shopOrigin), t.TempDir()
	day := time.Now().UTC().Add(-2 * time.Hour).Format(time.DateOnly)
	for name, args := range map[string][]string{
		"edit --project": {"memory", "edit", "--project", shopKey}, "edit": {"memory", "edit", "--cwd", shop},
		"run --project": {"memory", "run", "--project", shopKey}, "run --all": {"memory", "run", "--all"},
		"run --session": {"memory", "run", "--session", "s-1"}, "run --session, its hook": {"memory", "run", "--session", "s-1", "--cwd", plain},
		"digest --day": {"digest", "--day", day},
	} {
		for of, masks := range map[string]string{"its own": shopSlug, "another's": blogSlug} {
			t.Run(name+", "+of, func(t *testing.T) {
				startIn(t, plain)
				editing(t)
				r, claude := engineRelay(t)
				keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
				keep(t, appFor(r.configPath), masks, patterns(masks), time.Now())
				r.workedOn(shopOrigin, "s-1", plain, "")
				r.noted(shopKey, "note-1")
				got := runSessionConfig(t, r.configPath, args...)
				notes, prompt := r.notes(), called(t, claude)
				if got.code != 0 || strings.Contains(notes, customer) || strings.Contains(prompt, customer) {
					t.Errorf("got %+v, the engine was sent %s, and stored = %s; want all masked", got, prompt, notes)
				}
				if edits := args[1] == "edit"; edits && !strings.Contains(notes, "REDACTED") || !edits && !strings.Contains(prompt, "please fix") {
					t.Errorf("nothing was masked: %s and %s", notes, prompt)
				}
			})
		}
	}
}

// A folder that is looked at only for captureContent can bring a copy too, whose patterns
// count. A folder of another project, which would say nothing, is not asked for.
func TestACopyOfTheLastLookMasksToo(t *testing.T) {
	shop, blog, third := checkout(t, shopOrigin), checkout(t, blogOrigin), checkout(t, "git@github.com:acme/third.git")
	startIn(t, t.TempDir())
	editing(t)
	r, _ := engineRelay(t)
	keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
	r.workedOn(shopOrigin, "s-1", shop, "")
	r.workedOn(shopOrigin, "s-2", third, "")
	r.workedOn(shopOrigin, "s-3", blog, "")
	r.noted(shopKey, "note-1")
	ofThird := r.answers("github.com__acme__third", repoAnswer("github.com__acme__third", nil), 0)
	first := r.srv.answer
	ofShop := r.answers(shopSlug, patterns(shopSlug), 0)
	second := r.srv.answer
	r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool { return first(w, req) || second(w, req) }
	got := runSessionConfig(t, r.configPath, "memory", "edit", "--project", shopKey)
	if text := r.texts()["note-1"]; got.code != 0 || !strings.Contains(text, "changed") || strings.Contains(text, customer) {
		t.Errorf("got %+v and %q, want the edit, masked", got, text)
	}
	if ofShop() != 1 || ofThird() != 0 {
		t.Errorf("asked %d times for the project and %d for the other one", ofShop(), ofThird())
	}
}

// A project's repository is asked for when a session of this machine names a checkout, also
// one that needs no note, and nothing leaves content out.
func TestARunLooksAtTheFoldersOfItsProject(t *testing.T) {
	shop, plain := checkout(t, shopOrigin), t.TempDir()
	for name, args := range map[string][]string{
		"run --project": {"memory", "run", "--project", shopKey}, "run --all": {"memory", "run", "--all"},
		"run --session, its hook": {"memory", "run", "--session", "s-2", "--cwd", plain}, "edit --project": {"memory", "edit", "--project", shopKey},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, t.TempDir())
			editing(t)
			r, claude := engineRelay(t)
			r.noted(shopKey, "note-1")
			r.workedOn(shopOrigin, "s-1", shop, "")
			r.workedOn(shopOrigin, "s-2", plain, "")
			if err := r.backing.InsertHookEvent(t.Context(), session.Doc{"hook_event_name": session.MemoryEventName, "account_id": testAccount, "created_at": time.Now().UTC(), "session_id": "s-1",
				"memory": session.Doc{"kind": "session-summary", "id": "session-summary/s-1", "project": shopKey, "text": "done", "hash": "h1", "day": time.Now().UTC().Format(time.DateOnly)}}); err != nil {
				t.Fatal(err)
			}
			asked := r.answers(shopSlug, patterns(shopSlug), 0)
			if got := runSessionConfig(t, r.configPath, args...); got.code != 0 || asked() != 1 {
				t.Errorf("got %+v after %d requests, want one", got, asked())
			}
			if prompt := called(t, claude); strings.Contains(prompt, customer) || strings.Contains(r.notes(), customer) {
				t.Errorf("the engine was sent %s, stored = %s; want both masked", prompt, r.notes())
			}
		})
	}
}

// The folder whose settings say no text can be one of which git does not tell the origin at
// that moment. It is not taken for a folder of another project.
func TestAFolderWhoseProjectCannotBeToldIsNotPassedOver(t *testing.T) {
	blog, clone := checkout(t, blogOrigin), checkout(t, blogOrigin)
	writeIn(t, filepath.Join(clone, "mind-palace.config.yaml"), "remote:\n  project: other\n")
	for git, does := range map[string]string{"hangs": "exec sleep 15", "fails": "exit 128"} {
		for name, args := range map[string][]string{
			"run --project": {"memory", "run", "--project", blogKey}, "edit --project": {"memory", "edit", "--project", blogKey}, "run --session": {"memory", "run", "--session", "s-1"},
		} {
			t.Run(name+", git "+git, func(t *testing.T) {
				startIn(t, t.TempDir())
				ran := editing(t)
				r, claude := engineRelay(t)
				app := appFor(r.configPath)
				keep(t, app, blogSlug, repoAnswer(blogSlug, nil), time.Now())
				keep(t, app, "other", withoutContent("other"), time.Now())
				decide(t, app, clone, "other", withoutContent("other"), true)
				r.workedOn(blogOrigin, "s-2", clone, "")
				r.workedOn(blogOrigin, "s-1", blog, "")
				r.noted(blogKey, "note-1")
				gitThat(t, fmt.Sprintf(`case "$2 $3" in '%s remote') %s;; esac; exec %%s "$@"`, clone, does))
				was := r.notes()
				got := runSessionConfig(t, r.configPath, args...)
				if got.code != 10 || called(t, claude) != "" || ran() || r.notes() != was || strings.Contains(got.stderr, clone) {
					t.Errorf("got %+v and %s, want a refusal before anything ran", got, r.notes())
				}
			})
		}
	}
}

// A copy that cannot be read may ask for more than the others do, whichever repository it is of.
func TestACopyThatCannotBeReadStopsEachText(t *testing.T) {
	shop := checkout(t, shopOrigin)
	day := time.Now().UTC().Add(-2 * time.Hour).Format(time.DateOnly)
	for name, args := range map[string][]string{
		"run": {"memory", "run", "--cwd", shop}, "run --all": {"memory", "run", "--all"}, "run --session": {"memory", "run", "--session", "s-1", "--cwd", shop},
		"edit": {"memory", "edit", "--cwd", shop}, "digest": {"digest", "--day", day},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, shop)
			ran := editing(t)
			r, claude := engineRelay(t)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			r.workedOn(shopOrigin, "s-1", shop, "")
			r.noted(shopKey, "note-1")
			damage(t, r.configPath, filepath.Join("repositories", blogSlug+".json"))
			was := r.notes()
			if got := runSessionConfig(t, r.configPath, args...); got.code != 10 || !strings.Contains(got.stderr, "cannot be read") || called(t, claude) != "" || ran() || r.notes() != was {
				t.Errorf("got %+v and %s, want a refusal before anything ran", got, r.notes())
			}
		})
	}
}

// The machine's own captureContent: false holds in each of its folders, and for a project
// without one there is nothing to go by.
func TestAMachineWithoutContentStoresItsTextsWithoutText(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for name, tc := range map[string]struct {
		args   []string
		folder string // of the project's session, "" for none of this machine
	}{
		"run":                            {[]string{"memory", "run", "--cwd", shop}, shop},
		"run --project":                  {[]string{"memory", "run", "--project", shopKey}, shop},
		"run --project without a folder": {[]string{"memory", "run", "--project", shopKey}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, t.TempDir())
			claude := fakeClaude(t)
			r := newClaudeRelay(t, map[string]any{"memory": map[string]any{"engine": "claude"}, "captureContent": false})
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			r.workedOn(shopOrigin, "s-1", tc.folder, "")
			got := runSessionConfig(t, r.configPath, tc.args...)
			text, stored := r.texts()["session-summary/s-1"]
			if tc.folder == "" {
				if got.code != 10 || stored || called(t, claude) != "" || !strings.Contains(got.stderr, shopKey) {
					t.Errorf("got %+v and %q, want a refusal", got, r.texts())
				}
			} else if got.code != 0 || !stored || text != "" {
				t.Errorf("got %+v and %q, want the note without text", got, r.texts())
			}
		})
	}
}

// What an engine's agent remembers goes by what its run settled on, and not by the strictest
// settings, which leave content out.
func TestTheRunSettingsHaveTheContentThatTheRunKeeps(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	for name, tc := range map[string]struct {
		origin, folder string
		keeps          bool
	}{"the shop beside it": {shopOrigin, shop, true}, "the one without content": {blogOrigin, blog, false}} {
		t.Run(name, func(t *testing.T) {
			startIn(t, t.TempDir())
			r, claude := engineRelay(t)
			keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			r.workedOn(tc.origin, "s-1", tc.folder, "")
			if got := runSessionConfig(t, r.configPath, "memory", "run", "--session", "s-1", "--cwd", tc.folder); got.code != 0 {
				t.Fatalf("got %+v", got)
			}
			var s repocall.RunSettings
			if err := json.Unmarshal([]byte(envOf(t, claude, session.RunSettingsEnv)), &s); err != nil || s.CaptureContent == nil || *s.CaptureContent != tc.keeps {
				t.Errorf("%s = %s, %v; want captureContent %v", session.RunSettingsEnv, envOf(t, claude, session.RunSettingsEnv), err, tc.keeps)
			}
		})
	}
}

// One process stores by one value of captureContent.
func TestProjectsThatComeOutDifferentlyAreRefused(t *testing.T) {
	shop, blog, clone := checkout(t, shopOrigin), checkout(t, blogOrigin), checkout(t, blogOrigin)
	writeIn(t, filepath.Join(clone, "mind-palace.config.yaml"), "remote:\n  project: other\n") // no yes: the machine's own settings
	day := time.Now().UTC().Add(-2 * time.Hour).Format(time.DateOnly)
	for name, tc := range map[string]struct {
		args   []string
		folder string // of a session of blog
		origin string // of the other session, in second
		second string
		names  []string
	}{
		"run --all, two projects":     {[]string{"memory", "run", "--all"}, blog, shopOrigin, shop, []string{shopKey, blogKey, "--cwd"}},
		"digest, two projects":        {[]string{"digest", "--day", day}, blog, shopOrigin, shop, []string{shopKey, blogKey, "--git-origin"}},
		"run --project, two folders":  {[]string{"memory", "run", "--project", blogKey}, blog, blogOrigin, clone, []string{blogKey}},
		"edit --project, two folders": {[]string{"memory", "edit", "--project", blogKey}, blog, blogOrigin, clone, []string{blogKey}},
		"run --session, two folders":  {[]string{"memory", "run", "--session", "s-1", "--cwd", clone}, blog, blogOrigin, clone, []string{blogKey}},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, t.TempDir())
			ran := editing(t)
			r, claude := engineRelay(t)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
			r.workedOn(blogOrigin, "s-1", tc.folder, "")
			r.workedOn(tc.origin, "s-2", tc.second, "")
			r.noted(blogKey, "note-1")
			was := r.notes()
			got := runSessionConfig(t, r.configPath, tc.args...)
			if got.code != 10 || called(t, claude) != "" || ran() || r.notes() != was {
				t.Errorf("got %+v and %s, want a refusal before anything ran", got, r.notes())
			}
			for _, want := range tc.names {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr = %s, want %q in it", got.stderr, want)
				}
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

// Its own rule for its own text, and that of the shop beside it for the shop's.
func TestARunForARepositoryWithoutContentStoresItsNoteWithoutText(t *testing.T) {
	blog, shop := checkout(t, blogOrigin), checkout(t, shopOrigin)
	for name, args := range map[string][]string{
		"its folder": {"memory", "run", "--session", "s-1", "--cwd", blog}, "its sessions": {"memory", "run", "--project", blogKey},
		"the shop's folder": {"memory", "run", "--session", "s-2", "--cwd", shop}, "the shop": {"memory", "run", "--cwd", shop},
	} {
		t.Run(name, func(t *testing.T) {
			startIn(t, blog)
			r, _ := engineRelay(t)
			keep(t, appFor(r.configPath), blogSlug, withoutContent(blogSlug), time.Now())
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
			r.workedOn(blogOrigin, "s-1", blog, "")
			r.workedOn(shopOrigin, "s-2", shop, "")
			id, keeps := "s-1", strings.HasPrefix(name, "the shop")
			if keeps {
				id = "s-2"
			}
			got := runSessionConfig(t, r.configPath, args...)
			if text, there := r.texts()["session-summary/"+id]; got.code != 0 || !there || (text != "") != keeps {
				t.Errorf("got %+v and %q, want a note with text: %v", got, r.texts(), keeps)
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

// The rule is memory's own (memory.Service); this is that a command's store reaches it.
func TestThePinnedNoteKeepsItsTextWithoutContent(t *testing.T) {
	shop := checkout(t, shopOrigin)
	r := newClaudeRelay(t, nil)
	if got := r.remember("--kind", "pinned", "--cwd", shop); got.code != 0 {
		t.Fatalf("remember = %+v", got)
	}
	withConfig(t, r.configPath, map[string]any{"captureContent": false})
	got := runSessionConfig(t, r.configPath, "memory", "remember", "--kind", "pinned", "--cwd", shop, "another text")
	if got.code == 0 || !strings.Contains(got.stderr, "memory-pinned/"+shopKey+" has text and stays") {
		t.Errorf("remember = %+v, want it to say that the record stays", got)
	}
	if notes := r.notes(); strings.Count(notes, `"memory-pinned"`) != 1 || !strings.Contains(notes, "called "+customer) {
		t.Errorf("notes = %s, want the one with its text", notes)
	}
}
