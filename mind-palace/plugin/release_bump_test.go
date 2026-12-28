package plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// releaseRepo is a bare repository that stands in for GitHub, the release
// job's checkout of its main, and the commit whose push started the run.
type releaseRepo struct {
	t                      *testing.T
	dir, remote, job, bin  string
	pushed, output, pushes string
}

// newReleaseRepo publishes v1.2.3 in a fake `gh` and pushes a code change
// after it, so the plan of the run is a bump to v1.2.4.
func newReleaseRepo(t *testing.T) *releaseRepo {
	t.Helper()
	requireJq(t)
	dir := t.TempDir()
	r := &releaseRepo{
		t: t, dir: dir,
		remote: filepath.Join(dir, "remote.git"), job: filepath.Join(dir, "job"), bin: filepath.Join(dir, "bin"),
		output: filepath.Join(dir, "output"), pushes: filepath.Join(dir, "pushes"),
	}
	if err := os.MkdirAll(r.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	r.git(dir, "init", "-q", "--bare", "--initial-branch=main", r.remote)
	merge := filepath.Join(dir, "merge")
	r.git(dir, "clone", "-q", r.remote, merge)
	r.git(merge, "checkout", "-q", "-B", "main")
	for _, path := range []string{
		"scripts/release-plan.sh", "scripts/release-bump.sh", "scripts/build-binaries.sh", ".github/workflows/mind-palace.yml",
	} {
		text, err := os.ReadFile(filepath.Join(repoRoot(t), path))
		if err != nil {
			t.Fatal(err)
		}
		r.write(path, string(text))
	}
	r.write(".claude-plugin/plugin.json", "{\n  \"version\": \"1.2.3\"\n}\n")
	r.write("plugin.json", "{\n  \"version\": \"1.2.3\"\n}\n")
	r.write(".claude-plugin/marketplace.json", "{\n  \"plugins\": [{\n    \"version\": \"1.2.3\"\n  }]\n}\n")
	r.write(".agents/plugins/marketplace.json", "{\n  \"plugins\": [{}]\n}\n")
	r.merge("Release v1.2.3 [skip ci]")
	r.write("mind-palace/a.go", "package a\n")
	r.pushed = r.merge("A code change")
	r.git(dir, "clone", "-q", r.remote, r.job)

	// `gh release view v<version>`: every release in the file "released" has
	// all its assets, any other does not exist.
	r.release("v1.2.3")
	writeExecutable(t, r.bin, "gh", `#!/bin/bash
[ "$1 $2" = "release view" ] && grep -qxF "$3" "`+dir+`/released" && echo 99
`)
	return r
}

func (r *releaseRepo) git(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = []string{"HOME=" + r.dir, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// write changes a file of the clone that merge pushes from.
func (r *releaseRepo) write(path, text string) {
	r.t.Helper()
	path = filepath.Join(r.dir, "merge", path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

// merge pushes what write changed to the remote's main.
func (r *releaseRepo) merge(subject string) string {
	r.t.Helper()
	dir := filepath.Join(r.dir, "merge")
	r.git(dir, "add", "-A")
	r.git(dir, "commit", "-qm", subject)
	r.git(dir, "push", "-q", "origin", "main")
	return r.git(dir, "rev-parse", "HEAD")
}

// release marks a version as released with all its assets.
func (r *releaseRepo) release(tag string) {
	r.t.Helper()
	f, err := os.OpenFile(filepath.Join(r.dir, "released"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(tag + "\n"); err != nil {
		r.t.Fatal(err)
	}
}

// beforePush puts a `git` first on the script's PATH that runs body before
// each push, with the push's number in $n, and then the real git. land PATH
// TEXT in body is another merge that changes PATH.
func (r *releaseRepo) beforePush(body string) {
	r.t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		r.t.Fatal(err)
	}
	writeExecutable(r.t, r.bin, "git", `#!/bin/bash
real="`+real+`"
land() {
  local g=("$real" -C "`+r.dir+`/merge" -c user.name=t -c user.email=t@example.com)
  mkdir -p "`+r.dir+`/merge/$(dirname "$1")"
  echo "$2" > "`+r.dir+`/merge/$1"
  "${g[@]}" fetch -q origin && "${g[@]}" add -A && "${g[@]}" commit -qm "Another merge" && "${g[@]}" push -q origin HEAD:main
}
if [ "$1" = push ]; then
  echo push >> "`+r.pushes+`"
  n=$(wc -l < "`+r.pushes+`")
  { `+body+`
  } >&2 || exit 99
fi
exec "$real" "$@"
`)
}

// run runs the script as the release job does and returns its outputs.
func (r *releaseRepo) run(event, built string) (result, map[string]string) {
	r.t.Helper()
	res := runScriptIn(r.t, r.job, filepath.Join(r.job, "scripts/release-bump.sh"), "", []string{
		"HOME=" + r.dir, "PATH=" + r.bin + ":" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1",
		"GITHUB_ACTIONS=true", "GITHUB_OUTPUT=" + r.output,
	}, event, r.pushed, built)
	text, err := os.ReadFile(r.output)
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	out := map[string]string{}
	for line := range strings.Lines(string(text)) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		out[k] = v
	}
	return res, out
}

func (r *releaseRepo) wantPushes(want int) {
	r.t.Helper()
	text, _ := os.ReadFile(r.pushes)
	if got := strings.Count(string(text), "\n"); got != want {
		r.t.Errorf("%d pushes, want %d", got, want)
	}
}

func (r *releaseRepo) wantOutputs(res result, got, want map[string]string) {
	r.t.Helper()
	if res.code != 0 {
		r.t.Fatalf("code %d\n%s%s", res.code, res.stdout, res.stderr)
	}
	want["tag"] = "v" + want["version"]
	for k, v := range want {
		if got[k] != v {
			r.t.Errorf("%s=%q, want %q\n%s%s", k, got[k], v, res.stdout, res.stderr)
		}
	}
	if len(got) != 6 {
		r.t.Errorf("outputs %v, want 6", got)
	}
	if head := r.git(r.job, "rev-parse", "HEAD"); got["sha"] != head {
		r.t.Errorf("sha=%s, but the checkout that the job builds from is at %s", got["sha"], head)
	}
}

// wantBump checks that main is one bump to version on top of parent.
func (r *releaseRepo) wantBump(sha, version, parent string) {
	r.t.Helper()
	if main := r.git(r.remote, "rev-parse", "main"); main != sha {
		r.t.Errorf("sha=%s, but main is at %s", sha, main)
	}
	if got := r.git(r.remote, "log", "-1", "--format=%s|%an|%ae|%P", "main"); got !=
		"Release v"+version+" [skip ci]|github-actions[bot]|41898282+github-actions[bot]@users.noreply.github.com|"+parent {
		r.t.Errorf("the bump is %q, want v%s on %s", got, version, parent)
	}
	if got, want := r.git(r.remote, "diff", "--name-only", "main^", "main"),
		".claude-plugin/marketplace.json\n.claude-plugin/plugin.json\nplugin.json"; got != want {
		r.t.Errorf("the bump changes %q, want %q", got, want)
	}
	for _, path := range strings.Fields(".claude-plugin/plugin.json plugin.json .claude-plugin/marketplace.json") {
		if text := r.git(r.remote, "show", "main:"+path); !strings.Contains(text, `"version": "`+version+`"`) {
			r.t.Errorf("%s is not at %s:\n%s", path, version, text)
		}
	}
}

func TestReleaseBumpPushesTheBump(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`:`)
	res, out := r.run("push", "1.2.4")
	r.wantOutputs(res, out, map[string]string{"version": "1.2.4", "exists": "false", "publish": "true", "rebuild": "false"})
	r.wantBump(out["sha"], "1.2.4", r.pushed)
	r.wantPushes(1)
}

// A manual run bumps nothing, and a version bumped by hand is released as it
// is: neither pushes.
func TestReleaseBumpPushesNothingWithoutABump(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`:`)
	res, out := r.run("workflow_dispatch", "1.2.3")
	r.wantOutputs(res, out, map[string]string{"version": "1.2.3", "exists": "true", "publish": "false", "rebuild": "false", "sha": r.pushed})

	r = newReleaseRepo(t)
	r.beforePush(`:`)
	r.write(".claude-plugin/plugin.json", "{\n  \"version\": \"1.3.0\"\n}\n")
	r.write("plugin.json", "{\n  \"version\": \"1.3.0\"\n}\n")
	r.pushed = r.merge("A minor version")
	res, out = r.run("push", "1.3.0")
	r.wantOutputs(res, out, map[string]string{"version": "1.3.0", "exists": "false", "publish": "true", "rebuild": "false", "sha": r.pushed})
	r.wantPushes(0)
}

// A merge of code in the gap starts a run of its own, which releases both
// changes: this run ends without a release and without an error.
func TestReleaseBumpLeavesTheReleaseToALaterCodeMerge(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`land mind-palace/b.go "package a"`)
	res, out := r.run("push", "1.2.4")
	r.wantOutputs(res, out, map[string]string{"version": "1.2.4", "exists": "false", "publish": "false", "rebuild": "false"})
	if got := r.git(r.remote, "log", "-1", "--format=%s", "main"); got != "Another merge" {
		t.Errorf("main is at %q, want the other merge", got)
	}
	if !strings.Contains(res.stdout, "the later push's run releases it") {
		t.Errorf("no notice:\n%s", res.stdout)
	}
	r.wantPushes(1)
}

// A merge of documents in the gap starts no run, so this run releases the
// change on top of it.
func TestReleaseBumpTriesAgainAfterADocumentsMerge(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`[ "$n" -gt 2 ] || land docs/a.md "$n"`)
	res, out := r.run("push", "1.2.4")
	r.wantOutputs(res, out, map[string]string{"version": "1.2.4", "exists": "false", "publish": "true", "rebuild": "false"})
	r.wantBump(out["sha"], "1.2.4", r.git(filepath.Join(r.dir, "merge"), "rev-parse", "HEAD"))
	if text := r.git(r.job, "show", "HEAD:docs/a.md"); text != "2" {
		t.Errorf("the commit released has docs/a.md %q, want the second merge's", text)
	}
	r.wantPushes(3)
}

// The version is planned again too: when the planned one was released in the
// meantime, the next is, and the matrix's binaries no longer fit.
func TestReleaseBumpPlansTheVersionAgain(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`[ "$n" -gt 1 ] || { land docs/a.md x; echo v1.2.4 >> "` + r.dir + `/released"; }`)
	res, out := r.run("push", "1.2.4")
	r.wantOutputs(res, out, map[string]string{"version": "1.2.5", "exists": "false", "publish": "true", "rebuild": "true"})
	r.wantBump(out["sha"], "1.2.5", r.git(filepath.Join(r.dir, "merge"), "rev-parse", "HEAD"))
	r.wantPushes(2)
}

// A merge that lands while the push is running is found by the remote, which
// can not lock main at the value that git saw. A pre-push hook runs after git
// has read the remote's refs, so it lands in just that moment.
func TestReleaseBumpTriesAgainWhenMainMovesDuringThePush(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`:`)
	writeExecutable(t, filepath.Join(r.job, ".git/hooks"), "pre-push", `#!/bin/bash
[ ! -e "`+r.dir+`/landed" ] || exit 0
touch "`+r.dir+`/landed"
unset "${!GIT_@}"
cd "`+r.dir+`/merge" && mkdir -p docs && echo x > docs/a.md && git add -A &&
  git -c user.name=t -c user.email=t@example.com commit -qm "Another merge" && git push -q origin HEAD:main
`)
	res, out := r.run("push", "1.2.4")
	r.wantOutputs(res, out, map[string]string{"version": "1.2.4", "exists": "false", "publish": "true", "rebuild": "false"})
	r.wantBump(out["sha"], "1.2.4", r.git(filepath.Join(r.dir, "merge"), "rev-parse", "HEAD"))
	if !strings.Contains(res.stderr, "[remote rejected]") {
		t.Errorf("the remote did not reject the first push:\n%s", res.stderr)
	}
	r.wantPushes(2)
}

func TestReleaseBumpGivesUpWhenMainKeepsMoving(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`land docs/a.md "$n"`)
	res, out := r.run("push", "1.2.4")
	if res.code != 1 || !strings.Contains(res.stdout, "::error::main kept moving") || len(out) != 0 {
		t.Errorf("code %d, outputs %v\n%s%s", res.code, out, res.stdout, res.stderr)
	}
	if log := r.git(r.remote, "log", "--format=%s", "main"); strings.Contains(log, "v1.2.4") {
		t.Errorf("a bump reached main:\n%s", log)
	}
	r.wantPushes(5)
}

// A push that a rule of the remote refuses is not tried again, whatever the
// rule's message says.
func TestReleaseBumpFailsAtOnceWhenThePushFailsOtherwise(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`:`)
	writeExecutable(t, filepath.Join(r.remote, "hooks"), "pre-receive", "#!/bin/bash\necho 'main is protected (fetch first)' >&2\nexit 1\n")
	res, out := r.run("push", "1.2.4")
	if res.code != 1 || !strings.Contains(res.stderr, "main is protected") || !strings.Contains(res.stdout, "not because main moved") || len(out) != 0 {
		t.Errorf("code %d, outputs %v\n%s%s", res.code, out, res.stdout, res.stderr)
	}
	if main := r.git(r.remote, "rev-parse", "main"); main != r.pushed {
		t.Errorf("main moved to %s", main)
	}
	r.wantPushes(1)
}

// The script resets the checkout and pushes to main: started by hand it does
// neither.
func TestReleaseBumpRunsOnlyInActions(t *testing.T) {
	r := newReleaseRepo(t)
	r.beforePush(`:`)
	if err := os.WriteFile(filepath.Join(r.job, "mind-palace/a.go"), []byte("unsaved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := runScriptIn(t, r.job, filepath.Join(r.job, "scripts/release-bump.sh"), "",
		[]string{"HOME=" + r.dir, "PATH=" + r.bin + ":" + os.Getenv("PATH")}, "push", r.pushed, "1.2.4")
	if text, _ := os.ReadFile(filepath.Join(r.job, "mind-palace/a.go")); res.code != 2 || string(text) != "unsaved\n" {
		t.Errorf("code %d, a.go %q\n%s", res.code, text, res.stderr)
	}
	r.wantPushes(0)
}

// The release job calls the script, and the later steps read outputs that it
// writes.
func TestReleaseJobUsesTheOutputsOfReleaseBump(t *testing.T) {
	root := repoRoot(t)
	workflow, err := os.ReadFile(filepath.Join(root, ".github/workflows/mind-palace.yml"))
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts/release-bump.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(workflow), `run: scripts/release-bump.sh "$GITHUB_EVENT_NAME" "$GITHUB_SHA" "${{ needs.version.outputs.version }}"`) {
		t.Error("the release job does not call scripts/release-bump.sh")
	}
	for _, part := range strings.Split(string(workflow), "steps.version.outputs.")[1:] {
		name := part[:strings.IndexFunc(part, func(c rune) bool { return c < 'a' || c > 'z' })]
		if !strings.Contains(string(script), `echo "`+name+`=`) {
			t.Errorf("the workflow reads the output %q, which release-bump.sh does not write", name)
		}
	}
}
