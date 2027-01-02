package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/repocall"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// repoSettings is the result of `session repo-settings` in dir, which has to succeed.
func repoSettings(t *testing.T, path, dir string, args ...string) map[string]any {
	t.Helper()
	res, _ := sessionResult(t, runSessionConfig(t, path, append([]string{"repo-settings", "--cwd", dir}, args...)...)).(map[string]any)
	return res
}

// settingOf is what res, of repoSettings, says of a key, nil when nothing.
func settingOf(res map[string]any, key string) map[string]any {
	list, _ := res["settings"].([]any)
	for _, item := range list {
		if s, _ := item.(map[string]any); s["key"] == key {
			return s
		}
	}
	return nil
}

// bytesBelow is the bytes of each file below dir, and each folder, by name.
func bytesBelow(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			files[path] = "a folder"
			return err
		}
		raw, err := os.ReadFile(path)
		files[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// unchanged fails the test when do changes a file below dir.
func unchanged(t *testing.T, dir string, do func()) {
	t.Helper()
	before := bytesBelow(t, dir)
	do()
	if after := bytesBelow(t, dir); !maps.Equal(before, after) {
		t.Errorf("the config folder changed:\n%q\nwas\n%q", after, before)
	}
}

// retire has the machine keep folders of the shop that its answer no longer excludes.
func retire(t *testing.T, path, shop string, folders ...string) {
	t.Helper()
	keep(t, appFor(path), shopSlug, excludingAnswer(shopSlug, folders...), time.Now().Add(-time.Minute))
	hookIn(t, path, shop)
	keep(t, appFor(path), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	hookIn(t, path, shop)
	if got := retired(t, appFor(path)); len(got) != len(folders) {
		t.Fatalf("retired = %+v, want %q", got, folders)
	}
}

func TestRepoSettingsChangesNothingWithoutAFlag(t *testing.T) {
	srv := newSettingsServer(t)
	shop, bare := checkout(t, shopOrigin), checkout(t, "")
	slug := strings.ToLower(filepath.Base(bare))
	for name, set := range map[string]func(path string){
		"no copy":              func(string) {},
		"folders not yet kept": func(path string) { keep(t, appFor(path), shopSlug, excludingAnswer(shopSlug, "secret"), time.Now()) },
		"folders to retire": func(path string) {
			keep(t, appFor(path), shopSlug, excludingAnswer(shopSlug, "secret"), time.Now())
			hookIn(t, path, shop)
			keep(t, appFor(path), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		},
		"a held value": func(path string) { keep(t, appFor(path), shopSlug, cloudAnswer(shopSlug), time.Now()) },
		"a stale copy": func(path string) {
			keep(t, appFor(path), shopSlug, cloudAnswer(shopSlug), time.Now().Add(-time.Hour))
		},
		"an expired copy": func(path string) {
			keep(t, appFor(path), shopSlug, cloudAnswer(shopSlug), time.Now().Add(-25*time.Hour))
		},
		"a damaged copy": func(path string) {
			keep(t, appFor(path), shopSlug, cloudAnswer(shopSlug), time.Now())
			damage(t, path, "repositories/"+shopSlug+".json")
		},
		"damaged folders": func(path string) { damage(t, path, foldersFile) },
		"no yes":          func(path string) { keep(t, appFor(path), slug, excludingAnswer(slug, "secret"), time.Now()) },
	} {
		t.Run(name, func(t *testing.T) {
			starts, path := repoRefreshes(t), repoApp(t, srv.linked(nil)).sess.configPath
			set(path)
			for _, dir := range []string{shop, bare} {
				startIn(t, dir)
				unchanged(t, filepath.Dir(path), func() { repoSettings(t, path, dir) })
			}
			if asked := srv.asked(); len(asked) != 0 || len(*starts) != 0 {
				t.Errorf("asked %q and started %q, want nothing", asked, *starts)
			}
		})
	}
}

// Without a flag nothing may be written, so a folder that the copy let go since the last hook
// is not in the report. It is with --refresh.
func TestRefreshShowsAFolderThatNothingRetiredYet(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), shopSlug, excludingAnswer(shopSlug, "secret"), time.Now())
	hookIn(t, path, shop)
	keep(t, appFor(path), shopSlug, repoAnswer(shopSlug, nil), time.Now())
	folders, _ := repoSettings(t, path, shop, "--refresh")["folders"].([]any)
	if len(folders) != 1 || folders[0].(map[string]any)["retired"] != true || folders[0].(map[string]any)["folder"] != folderIn(t, shop, "secret") {
		t.Errorf("folders = %v, want the one that waits", folders)
	}
}

func TestRefreshRenewsAndPrints(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(map[string]any{"redactAtCapture": true, "excludePaths": []string{"/src/own"}})).sess.configPath
	answer := cloudAnswer(shopSlug)
	answer.Settings["peerGuard"] = reposettings.Setting{Value: json.RawMessage("false"), From: reposettings.FromPolicy}
	answer.Settings["captureLinks"] = reposettings.Setting{Value: json.RawMessage("true"), From: reposettings.FromWorkspace}
	answer.Settings["excludePaths"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: "secret", From: reposettings.FromWorkspace}}}
	srv.mu.Lock()
	srv.answers[shopSlug] = answer.WithRevision()
	srv.mu.Unlock()

	res := repoSettings(t, path, shop, "--refresh")
	if asked := srv.asked(); len(asked) != 1 {
		t.Errorf("asked %q, want one request", asked)
	}
	for key, want := range map[string]any{
		"project": shopSlug, "source": "origin", "root": reposettings.Root(t.Context(), shop), "workspace": "Acme",
		"authority": "workspace:w1", "allowed": "origin", "state": "fresh", "cloud_context": true,
		"refresh": "the server answered, and the copy is renewed", "capture": nil, "problem": nil, "accepted": nil,
	} {
		if res[key] != want {
			t.Errorf("%s = %v, want %v", key, res[key], want)
		}
	}
	for key, want := range map[string]map[string]any{
		"codeSync":        {"value": true, "own": false, "from": "project", "applies": false, "held": true},
		"redactAtCapture": {"value": false, "own": true, "from": "workspace", "applies": false, "held": true},
		"peerGuard":       {"value": false, "own": true, "from": "policy", "applies": true, "held": false},
		"captureLinks":    {"value": true, "own": true, "from": "workspace", "applies": true, "held": false},
		"excludePaths": {"value": []any{"/src/own", folderIn(t, shop, "secret")}, "own": []any{"/src/own"}, "from": "workspace",
			"applies": true, "held": false},
	} {
		got := settingOf(res, key)
		for field, value := range want {
			if fmt.Sprint(got[field]) != fmt.Sprint(value) {
				t.Errorf("%s: %s = %v, want %v", key, field, got[field], value)
			}
		}
		if why := fmt.Sprint(got["why"]); want["held"] == true && !strings.Contains(why, "--accept") || key == "captureLinks" && !strings.Contains(why, "itself") {
			t.Errorf("%s: why = %s", key, why)
		}
	}
	if notes, guidance := fmt.Sprint(res["notes"]), fmt.Sprint(res["guidance"]); !strings.Contains(notes, repoText) || !strings.Contains(guidance, "Run the tests.") || !strings.Contains(guidance, "Dana") {
		t.Errorf("notes = %s, guidance = %s", notes, guidance)
	}
	if folders, _ := res["folders"].([]any); len(folders) != 1 || folders[0].(map[string]any)["folder"] != folderIn(t, shop, "secret") {
		t.Errorf("folders = %v", res["folders"])
	}
	// The user turned the texts off, so the command does not bring them to an agent either.
	withConfig(t, path, map[string]any{"cloudContext": false})
	if res := repoSettings(t, path, shop); res["cloud_context"] != false || len(res["notes"].([]any))+len(res["guidance"].([]any)) != 0 || settingOf(res, "codeSync") == nil {
		t.Errorf("with cloudContext off: %v", res)
	}
}

// Each value that does not apply says why.
func TestRepoSettingsSaysWhyAValueDoesNotApply(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	const unusable = "/srv/[/x]/../y" // the matcher reads no glob in it
	answer := repoAnswer(shopSlug, map[string]string{"codeSync": "false", "peerGuard": "false", "codeSyncMaxFileBytes": "9000000"})
	answer.Settings["redactAtCapture"] = reposettings.Setting{Value: json.RawMessage("false"), From: reposettings.FromPolicy}
	answer.Settings["excludePaths"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: unusable, From: reposettings.FromPolicy}, {Value: "secret", From: reposettings.FromProject}}}
	answer = answer.WithRevision()
	for name, tc := range map[string]struct {
		age     time.Duration
		key     string
		applies bool
		why     string
	}{
		"one that protects":        {0, "codeSync", true, "<nil>"},
		"another":                  {0, "peerGuard", true, "<nil>"},
		"one that loosens":         {0, "codeSyncMaxFileBytes", false, "--accept"},
		"a policy's that loosens":  {0, "redactAtCapture", false, "policy"},
		"one that is overridden":   {0, "primeOnStart", false, "CLUED_PRIME_ON_START"},
		"expired, one that guards": {25 * time.Hour, "codeSync", true, "<nil>"},
		"expired, another":         {25 * time.Hour, "peerGuard", false, "24 hours"},
		"a list":                   {25 * time.Hour, "excludePaths", true, "secret"},
	} {
		t.Run(name, func(t *testing.T) {
			path := repoApp(t, srv.linked(map[string]any{"redactAtCapture": true, "codeSync": true})).sess.configPath
			if tc.key == "primeOnStart" {
				t.Setenv("CLUED_PRIME_ON_START", "1")
				answer.Settings["primeOnStart"] = reposettings.Setting{Value: json.RawMessage("false"), From: reposettings.FromProject}
			}
			keep(t, appFor(path), shopSlug, answer.WithRevision(), time.Now().Add(-tc.age))
			got := settingOf(repoSettings(t, path, shop), tc.key)
			why := fmt.Sprint(got["why"])
			if tc.key == "excludePaths" {
				if got["applies"] != true || !(strings.Contains(why, unusable) && !strings.Contains(why, "secret")) {
					t.Errorf("got %v, want the entry that cannot be used", got)
				}
				return
			}
			if got["applies"] != tc.applies || !strings.Contains(why, tc.why) {
				t.Errorf("got %v, want applies %v because of %q", got, tc.applies, tc.why)
			}
			if tc.key == "primeOnStart" && (got["value"] != false || got["own"] != true) {
				t.Errorf("got %v, want the value that was set and the one in force", got)
			}
		})
	}
}

func TestAllowAndDenyFromASubfolderAndThroughASymlink(t *testing.T) {
	srv := newSettingsServer(t)
	top := checkout(t, "")
	t.Setenv("HOME", filepath.Dir(top)) // a configuration is looked for up to there
	writeIn(t, filepath.Join(top, "mind-palace.config.yaml"), "remote:\n  project: acme-tool\n")
	inner, link := filepath.Join(top, "a", "b"), filepath.Join(t.TempDir(), "link")
	if err := errors.Join(os.MkdirAll(inner, 0o755), os.Symlink(top, link)); err != nil {
		t.Fatal(err)
	}
	srv.set("acme-tool", map[string]string{"peerGuard": "false"})
	places := []string{top, inner, link, filepath.Join(link, "a")}
	for _, from := range places {
		t.Run(strings.TrimPrefix(from, filepath.Dir(filepath.Dir(top))), func(t *testing.T) {
			path := repoApp(t, srv.linked(nil)).sess.configPath
			srv.asked()
			for _, tc := range []struct {
				flag, allowed, state string
				guards               bool
			}{{"--allow", "yes", "fresh", false}, {"--deny", "no", "undecided", true}, {"--allow", "yes", "fresh", false}} {
				res := repoSettings(t, path, from, tc.flag)
				if res["allowed"] != tc.allowed || res["state"] != tc.state || res["source"] != "config" || res["authority"] != "personal" || res["root"] != reposettings.Root(t.Context(), top) {
					t.Errorf("%s: %v", tc.flag, res)
				}
				if why := fmt.Sprint(settingOf(res, "peerGuard")["why"]); tc.flag == "--deny" && !strings.Contains(why, "refused") {
					t.Errorf("why = %s", why)
				}
				for _, dir := range places {
					if got := hookIn(t, path, dir).sessionConfig().PeerGuardEnabled(); got != tc.guards {
						t.Errorf("after %s a hook in %s has peerGuard %v", tc.flag, dir, got)
					}
				}
			}
			if asked := srv.asked(); len(asked) != 1 {
				t.Errorf("asked %q, want once, before the first decision", asked)
			}
		})
	}
}

// Without an answer there is no name to say yes to.
func TestAllowNeedsAnAuthority(t *testing.T) {
	bare := checkout(t, "")
	slug := strings.ToLower(filepath.Base(bare))
	for name, tc := range map[string]struct {
		keys map[string]any
		set  func(path string)
		want string
	}{
		"no such project":      {nil, func(string) {}, "no settings for repositories"},
		"no answer":            {nil, nil, "gave no answer"},
		"another login's copy": {nil, func(path string) { damageLogin(t, path, slug) }, "no settings for repositories"},
		"an excluded folder":   {map[string]any{"excludePaths": []string{bare}}, func(string) {}, "excludePaths"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newSettingsServer(t)
			path := repoApp(t, srv.linked(tc.keys)).sess.configPath
			if tc.set == nil {
				srv.goDown()
			} else {
				tc.set(path)
			}
			r := runSessionConfig(t, path, "repo-settings", "--cwd", bare, "--allow")
			if r.code != 10 || r.stdout != "" || !strings.Contains(r.stderr, tc.want) {
				t.Errorf("got %+v, want it to say %q", r, tc.want)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), reposettings.DecisionsFile)); !os.IsNotExist(err) {
				t.Errorf("a decision was written (%v)", err)
			}
		})
	}
}

// damageLogin keeps a copy for slug that another login got.
func damageLogin(t *testing.T, path, slug string) {
	t.Helper()
	other := reposettings.Identity{Server: "https://other.example", Credential: "c"}
	store := appFor(path).proc.Copies()
	n, err := store.Begin(t.Context())
	if err == nil {
		_, _, err = store.Commit(t.Context(), slug, n, other, func() (reposettings.Identity, bool) { return other, true },
			reposettings.Outcome{Kind: reposettings.Fresh, Answer: cloudAnswer(slug)})
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestAllowIsRefusedWhereTheSlugIsFromTheOrigin(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), shopSlug, cloudAnswer(shopSlug), time.Now())
	for _, flag := range []string{"--allow", "--deny"} {
		unchanged(t, filepath.Dir(path), func() {
			if r := runSessionConfig(t, path, "repo-settings", "--cwd", shop, flag); r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "origin") {
				t.Errorf("%s: %+v, want a bad request", flag, r)
			}
		})
	}
	if asked := srv.asked(); len(asked) != 0 {
		t.Errorf("asked %q", asked)
	}
}

func TestAllowWithDenyIsABadRequest(t *testing.T) {
	srv := newSettingsServer(t)
	bare := checkout(t, "")
	slug := strings.ToLower(filepath.Base(bare))
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), slug, cloudAnswer(slug), time.Now())
	for _, flags := range [][]string{{"--allow", "--deny"}, {"--deny", "--accept"}} {
		unchanged(t, filepath.Dir(path), func() {
			if r := runSessionConfig(t, path, append([]string{"repo-settings", "--cwd", bare}, flags...)...); r.code != 2 || r.stdout != "" {
				t.Errorf("%q: %+v, want a bad request", flags, r)
			}
		})
	}
}

func TestAcceptRecordsWhatItPrints(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	startIn(t, shop)
	path := repoApp(t, srv.linked(map[string]any{"redactAtCapture": true})).sess.configPath
	answer := cloudAnswer(shopSlug)
	keep(t, appFor(path), shopSlug, answer, time.Now())
	if cfg := commandApp(path).sessionConfig(); cfg.CodeSyncEnabled() || !cfg.RedactsAtCapture() {
		t.Fatal("a loosened value applies before anybody was told")
	}
	res := repoSettings(t, path, shop, "--accept")
	accepted, _ := res["accepted"].(map[string]any)
	if fmt.Sprint(accepted["settings"]) != "[redactAtCapture codeSync]" || accepted["notice"] != cloudNotice || accepted["freed"] != nil {
		t.Errorf("accepted = %v", accepted)
	}
	if cfg := commandApp(path).sessionConfig(); !cfg.CodeSyncEnabled() || cfg.RedactsAtCapture() {
		t.Error("the next call does not go by what was accepted")
	}
	c, _ := appFor(path).proc.Copies().Read(shopSlug)
	for _, m := range c.Announced {
		if m.Session != "" || m.Event != "" || m.At.IsZero() {
			t.Errorf("mark = %+v, want a time, and neither a session nor an event", m)
		}
	}
	if len(c.Announced) != 2 || c.GuidanceShown != answer.GuidanceRevision() {
		t.Errorf("the copy = %+v, want two marks and the guidance as shown", c)
	}
	// A hook that ran meanwhile goes on without them.
	running := appFor(path)
	store := running.proc.Copies()
	store.Call = reposettings.Call{Began: time.Now().Add(-time.Minute)}
	a := reposettings.Effective(path, c, true, c.Identity, reposettings.Use{Allowed: true, Root: shop, Now: time.Now(), Call: store.Call})
	if a.Config.CodeSyncEnabled() {
		t.Error("a call that began before goes by it")
	}
	if settingOf(repoSettings(t, path, shop), "codeSync")["applies"] != true {
		t.Error("the command does not say that it applies now")
	}
	again, _ := repoSettings(t, path, shop, "--accept")["accepted"].(map[string]any)
	if again["notice"] != nil || fmt.Sprint(again["settings"]) != "[]" {
		t.Errorf("accepted again = %v, want nothing new", again)
	}
}

func TestAcceptIsRefusedInACheckoutWithoutAYes(t *testing.T) {
	srv := newSettingsServer(t)
	bare := checkout(t, "")
	slug := strings.ToLower(filepath.Base(bare))
	path := repoApp(t, srv.linked(nil)).sess.configPath
	answer := cloudAnswer(slug)
	keep(t, appFor(path), slug, answer, time.Now())
	refused := func(when string) {
		t.Helper()
		unchanged(t, filepath.Dir(path), func() {
			if r := runSessionConfig(t, path, "repo-settings", "--cwd", bare, "--accept"); r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "--allow") {
				t.Errorf("%s: %+v, want a bad request", when, r)
			}
		})
	}
	refused("nobody was asked")
	decide(t, appFor(path), bare, slug, answer, false)
	refused("after a no")
	res := repoSettings(t, path, bare, "--allow", "--accept")
	if accepted, _ := res["accepted"].(map[string]any); res["allowed"] != "yes" || !strings.Contains(fmt.Sprint(accepted["settings"]), "codeSync") {
		t.Errorf("with a yes: %v", res)
	}
}

// What waits is shown, and that nothing of it applies.
func TestRepoSettingsShowsWhatWaitsForAYes(t *testing.T) {
	srv := newSettingsServer(t)
	bare := checkout(t, "")
	slug := strings.ToLower(filepath.Base(bare))
	path := repoApp(t, srv.linked(nil)).sess.configPath
	answer := cloudAnswer(slug)
	keep(t, appFor(path), slug, answer, time.Now())
	res := repoSettings(t, path, bare)
	s := settingOf(res, "codeSync")
	if res["allowed"] != "undecided" || res["state"] != "undecided" || res["workspace"] != "Acme" || s["value"] != true || s["applies"] != false || s["held"] != false || !strings.Contains(fmt.Sprint(s["why"]), "--allow") {
		t.Errorf("got %v", res)
	}
	if len(res["guidance"].([]any)) != 2 {
		t.Errorf("guidance = %v, want what a yes would add to each session", res["guidance"])
	}
	decide(t, appFor(path), bare, slug, answer, false)
	if res := repoSettings(t, path, bare); res["allowed"] != "no" || len(res["guidance"].([]any))+len(res["notes"].([]any)) != 0 {
		t.Errorf("after a no: %v", res)
	}
}

func TestLocalModeSaysSo(t *testing.T) {
	shop := checkout(t, shopOrigin)
	path := repoApp(t, nil).sess.configPath
	for _, args := range [][]string{nil, {"--refresh"}} {
		if res := repoSettings(t, path, shop, args...); res["state"] != "local" || res["capture"] != nil || res["problem"] != nil {
			t.Errorf("%q: %v", args, res)
		}
	}
	for _, flag := range []string{"--allow", "--deny", "--accept"} {
		if r := runSessionConfig(t, path, "repo-settings", "--cwd", shop, flag); r.code != 2 || !strings.Contains(r.stderr, "local mode") {
			t.Errorf("%s: %+v, want a bad request", flag, r)
		}
	}
}

func TestAcceptNamesAndFreesFolders(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	retire(t, path, shop, "secret", "private")
	secret, private := folderIn(t, shop, "secret"), folderIn(t, shop, "private")
	withConfig(t, path, map[string]any{"excludePaths": []string{private}}) // the user's own entry

	still := map[string]any{}
	for _, f := range repoSettings(t, path, shop)["folders"].([]any) {
		f := f.(map[string]any)
		still[f["folder"].(string)] = f["still_excluded"]
	}
	if want := map[string]any{secret: false, private: true}; !maps.Equal(still, want) {
		t.Errorf("still_excluded = %v, want %v", still, want)
	}
	accepted, _ := repoSettings(t, path, shop, "--accept")["accepted"].(map[string]any)
	want := fmt.Sprintf("clued cloud no longer excludes %q on this machine; sessions there are captured from now on, also those that were in it before.", secret)
	if accepted["freed"] != want {
		t.Errorf("freed = %v\nwant %s", accepted["freed"], want)
	}
	if left := retired(t, appFor(path)); len(left) != 0 {
		t.Errorf("retired = %+v, want none", left)
	}
	if got := appFor(path).sessionConfig().ExcludePaths; !slices.Equal(got, []string{private}) {
		t.Errorf("excludePaths = %q, want the user's own", got)
	}
}

// answersSlug has the server of r answer for the settings of slug as it is told to.
func answersSlug(r *claudeRelay, slug string) (with func(status int, body string)) {
	status, body := http.StatusOK, ""
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != reposettings.Path(slug) {
			return false
		}
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
		return true
	}
	return func(s int, b string) {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		status, body = s, b
	}
}

const noSuchProject = `{"ok":false,"error":{"kind":"NotFound","message":"no such project"}}`

// To free a folder nothing of a copy has to apply, so it needs no yes.
func TestAcceptFreesFoldersWithoutAYes(t *testing.T) {
	for name, retires := range map[string]func(t *testing.T, r *claudeRelay, bare, slug string){
		"the server no longer knows the project": func(t *testing.T, r *claudeRelay, bare, slug string) {
			answersSlug(r, slug)(http.StatusNotFound, noSuchProject)
			keep(t, appFor(r.configPath), slug, excludingAnswer(slug, "secret"), time.Now().Add(-time.Hour))
			r.event("PostToolUse", bare, "clears the copy")
		},
		"after a no": func(t *testing.T, r *claudeRelay, bare, _ string) {
			if res := repoSettings(t, r.configPath, bare, "--deny"); res["allowed"] != "no" {
				t.Fatalf("--deny: %v", res)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			bare := checkout(t, "")
			slug, secret := strings.ToLower(filepath.Base(bare)), folderIn(t, bare, "secret")
			if err := os.Mkdir(secret, 0o755); err != nil {
				t.Fatal(err)
			}
			r := newClaudeRelay(t, nil)
			answer := excludingAnswer(slug, "secret")
			keep(t, appFor(r.configPath), slug, answer, time.Now())
			decide(t, appFor(r.configPath), bare, slug, answer, true)
			r.event("PostToolUse", bare, "keeps the folder")
			retires(t, r, bare, slug)
			if got := retired(t, appFor(r.configPath)); len(got) != 1 {
				t.Fatalf("retired = %+v, want the folder", got)
			}
			inSecret := func(text string) string {
				r.event("PostToolUse", secret, text)
				events, _ := r.eventsOf(claudeSession)
				return events
			}
			if events := inSecret("of before"); strings.Contains(events, "of before") {
				t.Errorf("sent before anybody was told: %s", events)
			}
			accepted, _ := repoSettings(t, r.configPath, bare, "--accept")["accepted"].(map[string]any)
			if freed := fmt.Sprint(accepted["freed"]); !strings.Contains(freed, secret) || fmt.Sprint(accepted["settings"]) != "[]" || accepted["not_accepted"] == nil {
				t.Errorf("accepted = %v, want the folder, no value, and why", accepted)
			}
			if events := inSecret("of afterwards"); !strings.Contains(events, "of afterwards") {
				t.Errorf("sent = %s, want what came after the line", events)
			}
			// Now there is nothing left.
			unchanged(t, filepath.Dir(r.configPath), func() {
				if got := runSessionConfig(t, r.configPath, "repo-settings", "--cwd", bare, "--accept"); got.code != 2 || got.stdout != "" {
					t.Errorf("again: %+v, want a bad request", got)
				}
			})
		})
	}
}

// The guidance that waits for a yes is printed, and that is no notice of it.
func TestAcceptWithoutAYesRecordsNoText(t *testing.T) {
	srv := newSettingsServer(t)
	shop, bare := checkout(t, shopOrigin), checkout(t, "")
	slug := strings.ToLower(filepath.Base(bare))
	path := repoApp(t, srv.linked(nil)).sess.configPath
	retire(t, path, shop, "secret")
	keep(t, appFor(path), slug, cloudAnswer(slug), time.Now())
	accepted, _ := repoSettings(t, path, bare, "--accept")["accepted"].(map[string]any)
	if accepted["notice"] != nil || fmt.Sprint(accepted["settings"]) != "[]" || !strings.Contains(fmt.Sprint(accepted["not_accepted"]), "--allow") || len(retired(t, appFor(path))) != 0 {
		t.Errorf("accepted = %v, want the folder of the other checkout alone", accepted)
	}
	if c, _ := appFor(path).proc.Copies().Read(slug); c.GuidanceShown != "" || len(c.Announced) != 0 {
		t.Errorf("the copy = %+v, want nothing of it as told", c)
	}
}

func TestAcceptSaysWhyAValueWaitsAndNamesAWayOutThatWorks(t *testing.T) {
	command := regexp.MustCompile("`mind-palace session repo-settings (--[a-z]+)`")
	for name, tc := range map[string]struct {
		set   func(t *testing.T, r *claudeRelay, dir, slug string)
		says  []string
		never []string // what would not be true
		flag  string   // the way out, "" for none
	}{
		"undecided": {func(t *testing.T, r *claudeRelay, _, slug string) {
			keep(t, appFor(r.configPath), slug, cloudAnswer(slug), time.Now())
		}, []string{"no yes is recorded", "Acme"}, []string{"refused", "knows no"}, "--allow"},
		"denied": {func(t *testing.T, r *claudeRelay, dir, slug string) {
			keep(t, appFor(r.configPath), slug, cloudAnswer(slug), time.Now())
			decide(t, appFor(r.configPath), dir, slug, cloudAnswer(slug), false)
		}, []string{"refused in this checkout (--deny)", "takes that back"}, []string{"no yes is recorded", "nobody"}, "--allow"},
		"the server knows no such project any more": {func(t *testing.T, r *claudeRelay, dir, slug string) {
			keep(t, appFor(r.configPath), slug, cloudAnswer(slug), time.Now().Add(-time.Hour))
			decide(t, appFor(r.configPath), dir, slug, cloudAnswer(slug), true)
			answersSlug(r, slug)(http.StatusNotFound, noSuchProject)
			r.event("PostToolUse", dir, "ls")
		}, []string{"the server knows no such project"}, []string{"nobody", "no yes", "--allow"}, "--refresh"},
		"the server refuses": {func(t *testing.T, r *claudeRelay, dir, slug string) {
			keep(t, appFor(r.configPath), slug, cloudAnswer(slug), time.Now().Add(-time.Hour))
			decide(t, appFor(r.configPath), dir, slug, cloudAnswer(slug), true)
			answersSlug(r, slug)(http.StatusForbidden, `{"ok":false,"error":{"kind":"Forbidden","message":"no"}}`)
			r.event("PostToolUse", dir, "ls")
		}, []string{"the server refused the request"}, []string{"nobody", "no yes", "--allow"}, "--refresh"},
		"the server gave no answer a moment ago": {func(t *testing.T, r *claudeRelay, dir, slug string) {
			answersSlug(r, slug)(http.StatusInternalServerError, "")
			repoSettings(t, r.configPath, dir, "--refresh")
		}, []string{"the server gave no answer", "less than a minute ago", "once that minute is over"}, []string{"nobody", "no yes", "--allow"}, "--refresh"},
		"the server gave no answer a while ago": {func(t *testing.T, r *claudeRelay, dir, slug string) {
			answersSlug(r, slug)(http.StatusInternalServerError, "")
			repoSettings(t, r.configPath, dir, "--refresh")
			aMinuteLater(t, appFor(r.configPath), slug)
		}, []string{"the server gave no answer"}, []string{"nobody", "no yes", "--allow", "minute"}, "--refresh"},
		"nobody has asked": {func(*testing.T, *claudeRelay, string, string) {}, []string{"this machine has no answer"}, []string{"nobody", "no yes", "--allow"}, "--refresh"},
		"another login's answer": {func(t *testing.T, r *claudeRelay, _, slug string) { damageLogin(t, r.configPath, slug) },
			[]string{"another server or login"}, []string{"nobody", "no yes", "--allow"}, "--refresh"},
		"an excluded folder": {func(t *testing.T, r *claudeRelay, dir, _ string) {
			withConfig(t, r.configPath, map[string]any{"excludePaths": []string{dir}})
		}, []string{"excludePaths cover this folder"}, []string{"nobody", "no yes", "--allow", "--refresh"}, ""},
		"folders that cannot be read": {func(t *testing.T, r *claudeRelay, _, slug string) {
			keep(t, appFor(r.configPath), slug, cloudAnswer(slug), time.Now())
			damage(t, r.configPath, foldersFile)
		}, []string{"no yes is recorded", "no folder can be freed", foldersFile}, []string{"refused"}, "--allow"},
		"decisions that cannot be read": {func(t *testing.T, r *claudeRelay, dir, slug string) {
			keep(t, appFor(r.configPath), slug, cloudAnswer(slug), time.Now())
			decide(t, appFor(r.configPath), dir, slug, cloudAnswer(slug), true)
			damage(t, r.configPath, reposettings.DecisionsFile)
		}, []string{reposettings.DecisionsFile, "remove the file"}, []string{"nobody", "no yes", "--allow"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			bare := checkout(t, "")
			slug := strings.ToLower(filepath.Base(bare))
			r := newClaudeRelay(t, nil)
			tc.set(t, r, bare, slug)
			got := runSessionConfig(t, r.configPath, "repo-settings", "--cwd", bare, "--accept")
			if got.code != 2 || got.stdout != "" {
				t.Fatalf("got %+v, want a bad request", got)
			}
			for _, want := range tc.says {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("%s\nwant it to say %q", got.stderr, want)
				}
			}
			for _, untrue := range tc.never {
				if strings.Contains(got.stderr, untrue) {
					t.Errorf("%s\nis not true with %q", got.stderr, untrue)
				}
			}
			named := command.FindAllStringSubmatch(got.stderr, -1)
			if tc.flag == "" {
				if len(named) != 0 {
					t.Errorf("%s\nnames a command that cannot help", got.stderr)
				}
				return
			}
			if len(named) != 1 || named[0][1] != tc.flag {
				t.Fatalf("%s\nnames %q, want %s", got.stderr, named, tc.flag)
			}
			if strings.Contains(got.stderr, "minute") { // and not before
				if res := repoSettings(t, r.configPath, bare, tc.flag); !strings.Contains(fmt.Sprint(res["refresh"]), "nothing was asked") {
					t.Errorf("%s within the minute: %v, want no request", tc.flag, res)
				}
				aMinuteLater(t, appFor(r.configPath), slug)
			}
			// The reason is over, and the command that was named is all it takes, with the yes
			// that it may have to ask for.
			raw, _ := json.Marshal(cloudAnswer(slug))
			answersSlug(r, slug)(http.StatusOK, `{"ok":true,"result":`+string(raw)+`}`)
			if res := repoSettings(t, r.configPath, bare, tc.flag); res["authority"] != "workspace:w1" {
				t.Errorf("%s: %v, want the settings", tc.flag, res)
			}
			again := runSessionConfig(t, r.configPath, "repo-settings", "--cwd", bare, "--accept")
			for _, was := range tc.says {
				if again.code != 0 && strings.Contains(again.stderr, was) {
					t.Errorf("after %s it still says %q: %s", tc.flag, was, again.stderr)
				}
			}
			if tc.flag == "--allow" && again.code != 0 {
				t.Errorf("after --allow: %+v", again)
			}
		})
	}
	// Outside a repository only a person who decides has the server asked.
	t.Run("no repository", func(t *testing.T) {
		r, dir := newClaudeRelay(t, nil), t.TempDir()
		got := runSessionConfig(t, r.configPath, "repo-settings", "--cwd", dir, "--accept")
		if got.code != 2 || !strings.Contains(got.stderr, "in no git repository") || fmt.Sprint(command.FindAllStringSubmatch(got.stderr, -1)[0][1]) != "--allow" {
			t.Errorf("got %+v", got)
		}
	})
}

func TestAcceptFreesNothingItDidNotName(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	var folders []string
	for i := range 12 {
		folders = append(folders, fmt.Sprintf("secret-%02d", i))
	}
	retire(t, path, shop, folders...)
	for _, want := range []struct{ named, left int }{{10, 2}, {2, 0}} {
		accepted, _ := repoSettings(t, path, shop, "--accept")["accepted"].(map[string]any)
		freed, left := fmt.Sprint(accepted["freed"]), retired(t, appFor(path))
		if strings.Count(freed, `"`) != 2*want.named || len(left) != want.left {
			t.Errorf("freed %s and left %+v, want %d and %d", freed, left, want.named, want.left)
		}
		for _, f := range left {
			if strings.Contains(freed, f.Folder) || !slices.Contains(appFor(path).sessionConfig().ExcludePaths, f.Folder) {
				t.Errorf("%s was named, or is not excluded", f.Folder)
			}
		}
		if more := "2 more are named when the command is run again."; strings.Contains(freed, more) != (want.left == 2) || strings.Contains(freed, "session start") {
			t.Errorf("freed = %s", freed)
		}
	}
}

// brokenOut is an output that takes no more than some bytes.
type brokenOut struct{ room int }

func (b *brokenOut) Write(p []byte) (int, error) {
	n := min(b.room, len(p))
	if b.room -= n; n < len(p) {
		return n, errors.New("no space left")
	}
	return n, nil
}

func TestAcceptRecordsNothingWhenItCanNotPrint(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	retire(t, path, shop, "secret")
	keep(t, appFor(path), shopSlug, cloudAnswer(shopSlug), time.Now())
	for _, room := range []int{0, 100} {
		unchanged(t, filepath.Dir(path), func() {
			app, errOut := New(), &bytes.Buffer{}
			app.Stdout, app.Stderr, app.Stdin = &brokenOut{room}, errOut, strings.NewReader("")
			root := app.Root()
			root.SetArgs([]string{"session", "--config", path, "repo-settings", "--cwd", shop, "--accept"})
			if err := root.Execute(); err == nil || ExitCode(err) != 10 || !strings.Contains(errOut.String(), "nothing was recorded") {
				t.Errorf("with room for %d bytes: %v, %s", room, err, errOut)
			}
		})
	}
}

// The yes is recorded before, and stands.
func TestAllowWithAcceptSaysThatTheYesStandsWhenItCanNotPrint(t *testing.T) {
	srv := newSettingsServer(t)
	bare := checkout(t, "")
	slug := strings.ToLower(filepath.Base(bare))
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), slug, cloudAnswer(slug), time.Now())
	app, errOut := New(), &bytes.Buffer{}
	app.Stdout, app.Stderr, app.Stdin = &brokenOut{0}, errOut, strings.NewReader("")
	root := app.Root()
	root.SetArgs([]string{"session", "--config", path, "repo-settings", "--cwd", bare, "--allow", "--accept"})
	if err := root.Execute(); err == nil || ExitCode(err) != 10 || !strings.Contains(errOut.String(), "the yes for this checkout is recorded") || !strings.Contains(errOut.String(), "nothing was recorded as accepted") {
		t.Errorf("%v, %s", err, errOut)
	}
	if res := repoSettings(t, path, bare); res["allowed"] != "yes" || settingOf(res, "codeSync")["held"] != true {
		t.Errorf("afterwards: %v, want the yes, and the value held", res)
	}
}

// What was printed and could not be recorded does not apply, and the command says so.
func TestAcceptFailsWhenItCanNotRecord(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the mode of a folder does not stop a write")
	}
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	startIn(t, shop)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), shopSlug, cloudAnswer(shopSlug), time.Now())
	dir := filepath.Join(filepath.Dir(path), "repositories")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if r := runSessionConfig(t, path, "repo-settings", "--accept"); r.code != 10 || !strings.Contains(r.stderr, "could not be recorded") || strings.Contains(r.stderr, filepath.Dir(path)) {
		t.Errorf("got %+v", r)
	}
	if commandApp(path).sessionConfig().CodeSyncEnabled() {
		t.Error("the value applies")
	}
}

func TestTheCommandsTheQuestionNamesExist(t *testing.T) {
	srv := newSettingsServer(t)
	bare := checkout(t, "")
	startIn(t, bare)
	slug := strings.ToLower(filepath.Base(bare))
	path := repoApp(t, srv.linked(nil)).sess.configPath
	answer := cloudAnswer(slug)
	keep(t, appFor(path), slug, answer, time.Now())
	question := reposettings.Question(reposettings.Applied{Answer: answer}, slug)
	commands := regexp.MustCompile("`mind-palace session ([^`]*)`").FindAllStringSubmatch(question, -1)
	if len(commands) != 2 {
		t.Fatalf("the question names %q", commands)
	}
	for i, want := range []string{"yes", "no"} {
		res, _ := sessionResult(t, runSessionConfig(t, path, strings.Fields(commands[i][1])...)).(map[string]any)
		if res["allowed"] != want {
			t.Errorf("%s: allowed = %v, want %s", commands[i][0], res["allowed"], want)
		}
	}
}

// capture is the two fields of the command about what becomes of what is captured.
func capture(res map[string]any) (what, why string) {
	what, _ = res["capture"].(string)
	why, _ = res["capture_reason"].(string)
	return what, why
}

func TestTheCaptureWithADamagedCopyDependsOnTheServer(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	keep(t, appFor(path), shopSlug, maskingShop(), time.Now())
	damage(t, path, "repositories/"+shopSlug+".json")
	res := repoSettings(t, path, shop)
	what, why := capture(res)
	if shown, _ := appFor(path).proc.ShownFor(t.Context(), shop); what != repocall.CaptureByTheServer || what != shown.Capture || why != shown.Reason || !strings.Contains(why, shopSlug+".json") {
		t.Errorf("capture = %s (%s), and the report has %s (%s)", what, why, shown.Capture, shown.Reason)
	}
	if !strings.Contains(fmt.Sprint(res["problem"]), shopSlug+".json") {
		t.Errorf("problem = %v", res["problem"])
	}
}

func TestTheCaptureAfterARefreshIsWhatTheAnswerSettled(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	damaged := func() {
		keep(t, appFor(path), shopSlug, maskingShop(), time.Now())
		damage(t, path, "repositories/"+shopSlug+".json")
	}
	damaged()
	srv.goDown()
	if what, why := capture(repoSettings(t, path, shop, "--refresh")); what != repocall.CaptureWaits || !strings.Contains(why, shopSlug+".json") {
		t.Errorf("without an answer: capture = %s (%s)", what, why)
	}
	srv.mu.Lock()
	srv.down = false
	srv.answers[shopSlug] = maskingShop()
	srv.mu.Unlock()
	if err := os.Remove(filepath.Join(filepath.Dir(path), "repositories", shopSlug+".failed")); err != nil {
		t.Fatal(err)
	}
	res := repoSettings(t, path, shop, "--refresh")
	if what, why := capture(res); what+why != "" || res["state"] != "fresh" || res["problem"] != nil {
		t.Errorf("with an answer: %v", res)
	}
}

func TestTheCaptureWhenNothingCanBeAskedNamesTheFile(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	path := repoApp(t, srv.linked(nil)).sess.configPath
	if err := os.Mkdir(filepath.Join(filepath.Dir(path), "repositories.seq"), 0o700); err != nil {
		t.Fatal(err)
	}
	if what, _ := capture(repoSettings(t, path, shop)); what != "" {
		t.Errorf("without a request: capture = %s", what)
	}
	res := repoSettings(t, path, shop, "--refresh")
	what, why := capture(res)
	if what != repocall.CaptureStrictest || !strings.Contains(why, "repositories.seq cannot be written") || !strings.Contains(why, "once it can be written that is over") {
		t.Errorf("capture = %s (%s), want the file and what ends it", what, why)
	}
	if len(srv.asked()) != 0 || !strings.Contains(fmt.Sprint(res["problem"]), "repositories.seq") {
		t.Errorf("got %v", res)
	}
}

func TestNothingIsSaidOfTheCaptureWhereNothingIsCaptured(t *testing.T) {
	srv := newSettingsServer(t)
	shop := checkout(t, shopOrigin)
	for name, tc := range map[string]struct {
		keys map[string]any
		env  string
	}{
		"an excluded folder": {map[string]any{"excludePaths": []string{shop}}, ""},
		"an engine's run":    {nil, "1"},
	} {
		t.Run(name, func(t *testing.T) {
			path := repoApp(t, srv.linked(tc.keys)).sess.configPath
			keep(t, appFor(path), shopSlug, maskingShop(), time.Now())
			damage(t, path, "repositories/"+shopSlug+".json")
			t.Setenv(session.NoCaptureEnv, tc.env)
			for _, args := range [][]string{nil, {"--refresh"}} {
				if what, why := capture(repoSettings(t, path, shop, args...)); what+why != "" {
					t.Errorf("%q: capture = %s (%s), want nothing", args, what, why)
				}
			}
		})
	}
}

// keptAfterLogout is each name in the config folder that begins as those of the store do. The
// lock stays: it is held while the others are removed, and a process that waits for it would
// else hold another file than the next one.
func keptAfterLogout(t *testing.T, path string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "repositories") && e.Name() != "repositories.lock" {
			names = append(names, e.Name())
		}
	}
	return names
}

// storeFiles is the bytes of each file of the store beside the config file, but for its lock.
func storeFiles(t *testing.T, path string) map[string]string {
	t.Helper()
	files := bytesBelow(t, filepath.Dir(path))
	maps.DeleteFunc(files, func(name, _ string) bool {
		rel, _ := filepath.Rel(filepath.Dir(path), name)
		return !strings.HasPrefix(rel, "repositories") || rel == "repositories.lock"
	})
	return files
}

func TestAFetchThatEndsAfterLogoutWritesNothing(t *testing.T) {
	for _, args := range [][]string{{"logout"}, {"logout", "--keep-config"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			r := newClaudeRelay(t, nil)
			shop := checkout(t, shopOrigin)
			asked, answer := make(chan struct{}), make(chan struct{})
			r.srv.mu.Lock()
			r.srv.answer = func(w http.ResponseWriter, req *http.Request) bool {
				switch req.URL.Path {
				case reposettings.Path(shopSlug):
					close(asked)
					<-answer
					raw, _ := json.Marshal(maskingShop())
					_, _ = fmt.Fprintf(w, `{"ok":true,"result":%s}`, raw)
				case meCurrentToken:
					_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
				default:
					return false
				}
				return true
			}
			r.srv.mu.Unlock()
			done := make(chan run, 1)
			go func() { done <- runSessionConfig(t, r.configPath, "repo-settings", "--refresh", "--cwd", shop) }()
			<-asked
			if got := runSessionConfig(t, r.configPath, args...); got.code != 0 {
				t.Errorf("logout = %+v", got)
			}
			close(answer)
			// The command of a machine that stays linked shows the answer it has in hand.
			linked := len(args) > 1
			if got := <-done; got.code != 0 || strings.Contains(got.stdout, `"fresh"`) != linked || strings.Contains(got.stdout, "its answer could not be kept") != linked {
				t.Errorf("the refresh = %+v, want the settings only of a machine that is linked (%v)", got, linked)
			}
			if names := keptAfterLogout(t, r.configPath); len(names) != 0 {
				t.Errorf("after the logout there is %q", names)
			}
		})
	}
}
