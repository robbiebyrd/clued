package gitinfo

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

// facts is what every function but Remotes says of dir.
func facts(t *testing.T, dir string) map[string]any {
	t.Helper()
	ctx := context.Background()
	status, err := StatusPaths(ctx, dir)
	if err != nil {
		t.Errorf("StatusPaths: %v", err)
	}
	files, err := ListFiles(ctx, dir)
	if err != nil {
		t.Errorf("ListFiles: %v", err)
	}
	tree, err := TreeOIDs(ctx, dir)
	if err != nil {
		t.Errorf("TreeOIDs: %v", err)
	}
	return map[string]any{
		"Origin": Origin(ctx, dir), "Branch": Branch(ctx, dir), "Root": Root(ctx, dir), "Head": Head(ctx, dir),
		"DefaultBranch": DefaultBranch(ctx, dir), "StatusPaths": status, "ListFiles": files, "TreeOIDs": tree,
	}
}

// What git reads from the environment, as in a hook, names another
// repository; every answer is still about the one dir is in, also when that
// is a linked worktree or a submodule.
func TestTheFolderDecidesWhateverTheEnvironmentNames(t *testing.T) {
	dir, other, inner := newRepo(t), newRepo(t), newRepo(t)
	writeFile(t, dir, "sub/a.txt", "a")
	commitAll(t, dir, "a")
	runGit(t, dir, "branch", "main")
	runGit(t, dir, "remote", "add", "origin", "https://example.com/a.git")
	runGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", inner, "module")
	module := filepath.Join(dir, "module")
	runGit(t, module, "remote", "set-url", "origin", "https://example.com/module.git")
	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, dir, "worktree", "add", "-q", "-b", "linked", linked)
	writeFile(t, linked, "new.txt", "new")

	runGit(t, other, "checkout", "-q", "-b", "other")
	writeFile(t, other, "other.txt", "other")
	commitAll(t, other, "other")
	runGit(t, other, "remote", "add", "origin", "https://example.com/other.git")

	folders := map[string]struct{ dir, origin, branch string }{
		"repository":      {dir, "https://example.com/a.git", "test-branch"},
		"subfolder":       {filepath.Join(dir, "sub"), "https://example.com/a.git", "test-branch"},
		"linked worktree": {linked, "https://example.com/a.git", "linked"},
		"submodule":       {module, "https://example.com/module.git", "test-branch"},
	}
	want := map[string]map[string]any{}
	for name, f := range folders {
		want[name] = facts(t, f.dir)
		if o, b := want[name]["Origin"], want[name]["Branch"]; o != f.origin || b != f.branch {
			t.Fatalf("%s: origin %q, branch %q", name, o, b)
		}
	}

	gitDir := filepath.Join(other, ".git")
	for name, env := range map[string]map[string]string{
		"GIT_DIR":                    {"GIT_DIR": gitDir},
		"GIT_DIR and GIT_WORK_TREE":  {"GIT_DIR": gitDir, "GIT_WORK_TREE": other},
		"GIT_WORK_TREE":              {"GIT_WORK_TREE": other},
		"GIT_INDEX_FILE":             {"GIT_INDEX_FILE": filepath.Join(gitDir, "index")},
		"GIT_COMMON_DIR":             {"GIT_COMMON_DIR": gitDir},
		"GIT_DIR of the main folder": {"GIT_DIR": filepath.Join(dir, ".git"), "GIT_INDEX_FILE": filepath.Join(dir, ".git", "index")},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range env {
				t.Setenv(k, v)
			}
			for folder, f := range folders {
				got := facts(t, f.dir)
				for fact, w := range want[folder] {
					if !reflect.DeepEqual(got[fact], w) {
						t.Errorf("%s: %s = %v, want %v", folder, fact, got[fact], w)
					}
				}
			}
		})
	}
}

// Configuration given in the environment names no repository and is set on
// purpose, so it still counts.
func TestConfigurationInTheEnvironmentStillCounts(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "remote", "add", "origin", "short:a.git")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.https://example.com/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "short:")
	if got := Origin(context.Background(), dir); got != "https://example.com/a.git" {
		t.Errorf("GIT_CONFIG_COUNT: Origin = %q", got)
	}
	t.Setenv("GIT_CONFIG_COUNT", "0")
	global := t.TempDir()
	writeFile(t, global, "config", "[url \"https://example.org/\"]\n\tinsteadOf = short:\n")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(global, "config"))
	if got := Origin(context.Background(), dir); got != "https://example.org/a.git" {
		t.Errorf("GIT_CONFIG_GLOBAL: Origin = %q", got)
	}
}
