package cli

import (
	"io/fs"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// credential is a password in a remote's URL: nothing may print or keep it.
const credential = "s3cret-remote-password"

// ghAnswering puts a gh on PATH that appends its arguments to the returned
// file and then runs script.
func ghAnswering(t *testing.T, script string) (calls string) {
	t.Helper()
	calls = filepath.Join(t.TempDir(), "calls")
	fakeGH(t, `echo "$@" >> "`+calls+`"`+"\n"+script)
	return calls
}

func visibilityScript(v string) string { return `echo '{"visibility":"` + v + `"}'` }

func ghCalls(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "\n")
}

// repoWith makes dir a repository and adds the remote as origin ("" adds none).
func repoWith(t *testing.T, dir, remote string) {
	t.Helper()
	if _, err := osexec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	cmds := [][]string{{"init", "-q"}}
	if remote != "" {
		cmds = append(cmds, []string{"remote", "add", "origin", remote})
	}
	for _, args := range cmds {
		if out, err := osexec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// creditedRepo is a repository with the remote ("" for none) and the
// sessionIds value ("" for no config file), inside a session.
func creditedRepo(t *testing.T, remote, sessionIDs string) (root, plans string) {
	t.Helper()
	root = t.TempDir()
	repoWith(t, root, remote)
	if sessionIDs != "" {
		if err := os.WriteFile(filepath.Join(root, "mind-palace.config.yaml"), []byte("sessionIds: "+sessionIDs+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(sessionIDEnv, testSessionID)
	return root, filepath.Join(root, "docs", "plans")
}

func createPlanIn(t *testing.T, root string) (id string, r run) {
	t.Helper()
	wd, _ := os.Getwd()
	args := []string{"plan", "create", "--input", filepath.Join(wd, "..", "testdata", "create-impl.json")}
	if cfg := filepath.Join(root, "mind-palace.config.yaml"); fileExists(cfg) {
		args = append([]string{"--config", cfg}, args...)
	}
	r = exec(t, filepath.Join(root, "docs", "plans"), args...)
	if r.code != 0 {
		t.Fatalf("create: %+v", r)
	}
	return result(t, r)["frontMatter"].(map[string]any)["id"].(string), r
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestSessionIDsFollowTheSettingAndTheRemote(t *testing.T) {
	const github = "https://github.com/acme/thing.git"
	for _, tc := range []struct {
		name, setting, remote, gh string
		want                      bool
		asked                     int
	}{
		{"auto, no remote", "", "", visibilityScript("PUBLIC"), true, 0},
		{"auto, private", "", github, visibilityScript("PRIVATE"), true, 1},
		{"auto, public", "", github, visibilityScript("PUBLIC"), false, 1},
		{"auto, internal", "", github, visibilityScript("INTERNAL"), false, 1},
		{"auto, gh logged out", "", github, "exit 4", false, 1},
		{"auto, not GitHub", "", "https://git.example.com/acme/thing.git", visibilityScript("PRIVATE"), false, 0},
		{"auto written out, private", "auto", github, visibilityScript("PRIVATE"), true, 1},
		{"always, public", "always", github, visibilityScript("PUBLIC"), true, 0},
		{"never, private", "never", github, visibilityScript("PRIVATE"), false, 0},
		{"never, no remote", "never", "", visibilityScript("PRIVATE"), false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, plans := creditedRepo(t, tc.remote, tc.setting)
			calls := ghAnswering(t, tc.gh)
			id, _ := createPlanIn(t, root)
			doc := planFile(t, plans)
			if got := strings.Contains(doc, testSessionID); got != tc.want {
				t.Errorf("session id written = %v, want %v:\n%s", got, tc.want, doc)
			}
			if !tc.want && strings.Contains(doc, "sessions:") {
				t.Errorf("an empty sessions field:\n%s", doc)
			}
			args := []string{"plan", "set-priority", id, "1"}
			if tc.setting != "" {
				args = append([]string{"--config", filepath.Join(root, "mind-palace.config.yaml")}, args...)
			}
			if r := exec(t, plans, args...); r.code != 0 {
				t.Fatalf("set-priority: %+v", r)
			}
			if got := ghCalls(t, calls); got != tc.asked {
				t.Errorf("gh ran %d times for two writes, want %d", got, tc.asked)
			}
		})
	}
}

func TestSessionIDsAlreadyInAFileStay(t *testing.T) {
	root, plans := creditedRepo(t, "", "")
	id, _ := createPlanIn(t, root) // no remote yet: credited
	repoWith(t, root, "https://github.com/acme/thing.git")
	ghAnswering(t, visibilityScript("PUBLIC"))
	t.Setenv(sessionIDEnv, "bbbbbbbb-0000-4000-8000-000000000000")
	if r := exec(t, plans, "plan", "set-priority", id, "1"); r.code != 0 {
		t.Fatalf("set-priority: %+v", r)
	}
	doc := planFile(t, plans)
	if !strings.Contains(doc, "sessions:\n  - "+testSessionID+"\n") || strings.Contains(doc, "bbbbbbbb") {
		t.Errorf("want the first session kept and the second left out:\n%s", doc)
	}
}

// A gh that never answers, and a child of it that keeps the output open,
// hold the first write for the time limit only and the next not at all.
func TestAWriteDoesNotWaitForAVisibilityNobodyAnswers(t *testing.T) {
	root, plans := creditedRepo(t, "git@github.com:acme/thing.git", "")
	calls := ghAnswering(t, "sleep 20")
	start := time.Now()
	id, r := createPlanIn(t, root)
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("the first write took %v", took)
	}
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
	start = time.Now()
	if r := exec(t, plans, "plan", "set-priority", id, "1"); r.code != 0 {
		t.Fatalf("set-priority: %+v", r)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the second write took %v", took)
	}
	if got := ghCalls(t, calls); got != 1 {
		t.Errorf("gh ran %d times", got)
	}
	if doc := planFile(t, plans); strings.Contains(doc, "sessions:") {
		t.Errorf("credited:\n%s", doc)
	}
}

func TestNoCredentialOfARemoteIsPrintedOrKept(t *testing.T) {
	root, _ := creditedRepo(t, "https://someone:"+credential+"@github.com/acme/thing.git", "")
	calls := ghAnswering(t, "echo 'gh: "+credential+"' >&2; exit 1")
	_, r := createPlanIn(t, root)
	if strings.Contains(r.stdout+r.stderr, credential) {
		t.Errorf("printed: %+v", r)
	}
	if ghCalls(t, calls) != 1 {
		t.Error("gh was not asked")
	}
	if b, _ := os.ReadFile(calls); strings.Contains(string(b), credential) {
		t.Errorf("gh arguments: %s", b)
	}
	files := 0
	err := filepath.WalkDir(os.Getenv("HOME"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(p)
		if strings.Contains(string(b)+p, credential) {
			t.Errorf("%s holds the credential", p)
		}
		return err
	})
	if err != nil || files == 0 {
		t.Errorf("files under the home folder: %d, %v (want the cached answer)", files, err)
	}
}

func TestSessionIDsRefusesAnotherValue(t *testing.T) {
	root, plans := creditedRepo(t, "", "sometimes")
	r := exec(t, plans, "--config", filepath.Join(root, "mind-palace.config.yaml"), "config")
	if r.code == 0 || !strings.Contains(r.stderr, "sessionIds must be auto, always or never") {
		t.Errorf("config: %+v", r)
	}
}
