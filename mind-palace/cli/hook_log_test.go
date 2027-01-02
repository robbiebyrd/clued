package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// Each of these ends only when somebody removes the file, so each place where it shows has
// to say which one and what is lost with it.
func TestAFileThatCannotBeReadIsNamedWithWhatEndsIt(t *testing.T) {
	for file, tc := range map[string]struct {
		origin, after string
	}{
		"repositories/" + shopSlug + ".json": {shopOrigin, "the copy is fetched again"},
		"repositories-folders.json":          {shopOrigin, "the folders are kept again at the next hook in each checkout"},
		"repositories-allowed.json":          {"", "the decisions must be made again"},
	} {
		t.Run(file, func(t *testing.T) {
			dir := checkout(t, tc.origin)
			startIn(t, dir)
			r := newClaudeRelay(t, nil)
			slug := shopSlug
			if tc.origin == "" {
				slug = strings.ToLower(filepath.Base(dir))
			}
			strict := masking(slug, `CUSTOMER-[0-9]+`, nil)
			keep(t, appFor(r.configPath), slug, strict, time.Now())
			damage(t, r.configPath, filepath.FromSlash(file))
			says := func(where, text string) {
				t.Helper()
				if !strings.Contains(text, file) || !strings.Contains(text, "remove the file to end this, and "+tc.after) || strings.Contains(text, r.configDir) {
					t.Errorf("%s = %s\nwant %s by its name, and what ends it", where, text, file)
				}
			}
			r.event("PostToolUse", dir, "words")
			r.waiting(1)
			says("hook.log", strings.Join(r.log(), "\n"))
			got := r.remember()
			if got.code != 10 {
				t.Errorf("remember = %+v, want it to refuse", got)
			}
			says("the command's message", got.stderr)
			if got = runSessionConfig(t, r.configPath, "repo-settings"); got.code != 0 {
				t.Errorf("repo-settings = %+v", got)
			}
			says("repo-settings", got.stdout)

			r.answers(slug, strict, 0)
			if err := os.Remove(filepath.Join(r.configDir, filepath.FromSlash(file))); err != nil {
				t.Fatal(err)
			}
			r.event("PostToolUse", dir, "ls")
			r.waiting(0)
		})
	}
}

// A problem that lasts is one line for a session, however many hooks it has, and another one
// when it changes.
func TestALastingProblemIsOneLineForASession(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	r := newClaudeRelay(t, nil)
	keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	keep(t, appFor(r.configPath), blogSlug, repoAnswer(blogSlug, nil), time.Now())
	wants := func(n int, text string) {
		t.Helper()
		if lines := r.log(); len(lines) != n || n > 0 && !strings.Contains(lines[n-1], text) {
			t.Errorf("hook.log = %q, want %d lines, the last with %q", lines, n, text)
		}
	}
	damage(t, r.configPath, filepath.Join("repositories", blogSlug+".json"))
	r.line(blog, "a line of the other repository")
	r.wait("sid-b", blog, map[string]any{"prompt": "words"})
	for range 3 {
		r.event("PostToolUse", shop, "ls")
	}
	r.waiting(1)
	wants(2, "a waiting event goes on waiting")
	if first := r.log()[0]; !strings.Contains(first, "a line of the transcript waits") {
		t.Errorf("hook.log begins with %q", first)
	}

	writeIn(t, filepath.Join(shop, "mind-palace.config.json"), "{")
	for range 3 {
		r.event("PostToolUse", shop, "ls")
	}
	wants(3, repocall.ErrConfig.Error())
	app := appFor(r.configPath)
	for range 2 {
		for _, id := range []string{"sid-2", "sid-3"} {
			app.proc.HookSession = id
			app.proc.Problem(repocall.ErrConfig)
		}
	}
	wants(5, "session=sid-3")
}

func TestNothingIsSaidAgainWhileItIsAtTheEndOfTheLog(t *testing.T) {
	log := hookLog{path: filepath.Join(t.TempDir(), "hook.log")}
	log.writeOnce("a\nb")
	log.writeOnce("a b")
	log.writeOnce("a") // no part of a line counts
	if lines := fileLines(t, log.path); len(lines) != 2 {
		t.Errorf("hook.log = %q, want two lines", lines)
	}
	log.write(strings.Repeat("x", saidIn))
	log.writeOnce("a")
	if lines := fileLines(t, log.path); len(lines) != 4 {
		t.Errorf("%d lines, want the problem again", len(lines))
	}
}

// Nobody sees what the run of a hook prints, and nothing makes its note up.
func TestAMemoryRunOfAHookThatRefusesSaysSoInHookLog(t *testing.T) {
	shop := checkout(t, shopOrigin)
	startIn(t, shop)
	r := newClaudeRelay(t, nil)
	r.worked("s-worked", shop, "")
	damage(t, r.configPath, foldersFile)
	run := func(more ...string) {
		t.Helper()
		if got := runSessionConfig(t, r.configPath, append([]string{"memory", "run", "--session", "s-worked", "--cwd", shop}, more...)...); got.code != 10 {
			t.Errorf("memory run = %+v, want it to refuse", got)
		}
	}
	run() // somebody sees the message of this one
	if lines := r.log(); len(lines) != 0 {
		t.Errorf("hook.log = %q, want none", lines)
	}
	run("--quiet", "--checkpoint")
	lines := r.log()
	if len(lines) != 1 || !strings.Contains(lines[0], "memory run session=s-worked: no note is written: ") || !strings.Contains(lines[0], foldersFile) || strings.Contains(lines[0], r.configDir) {
		t.Errorf("hook.log = %q, want one line with the reason", lines)
	}
}

func TestAProblemInHookLogHasNoPathOfTheConfigFolder(t *testing.T) {
	shop := checkout(t, shopOrigin)
	r := newClaudeRelay(t, nil)
	if err := os.Mkdir(filepath.Join(r.configDir, "repositories.seq"), 0o700); err != nil {
		t.Fatal(err)
	}
	app := appFor(r.configPath)
	app.beforeListeners(context.Background(), repoEvent(agenthook.KindSessionStart, shop), false)
	lines := r.log()
	if len(lines) != 1 || !strings.Contains(lines[0], "repositories.seq") || strings.Contains(lines[0], r.configDir) {
		t.Errorf("hook.log = %q, want the name of the file alone", lines)
	}
	_, _, err := app.proc.Copies().Renew(t.Context(), nil, shopSlug, reposettings.Identity{}, nil)
	if !errors.Is(err, reposettings.ErrAskLater) || strings.Contains(err.Error(), r.configDir) {
		t.Errorf("Renew = %v, want the name of the file alone", err)
	}
}
