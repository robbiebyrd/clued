package gitinfo

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestRemotes(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	if got, err := Remotes(ctx, dir); err != nil || len(got) != 0 {
		t.Fatalf("no remote: %q, %v", got, err)
	}
	runGit(t, dir, "remote", "add", "origin", "https://example.com/a.git")
	runGit(t, dir, "remote", "set-url", "--push", "origin", "git@example.com:b.git")
	runGit(t, dir, "config", "remote.origin.promisor", "true")
	runGit(t, dir, "config", "remote.origin.partialclonefilter", "blob:none")
	runGit(t, dir, "remote", "add", "upstream", "short:c")
	runGit(t, dir, "config", "url.https://example.com/.insteadOf", "short:")
	want := []string{"https://example.com/a.git", "git@example.com:b.git", "https://example.com/c"}
	if got, err := Remotes(ctx, dir); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Remotes = %q, %v; want %q", got, err, want)
	}
}

// `git push -u <url>` publishes a repository without naming a remote.
func TestRemotesHasTheURLsBranchesUse(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	runGit(t, dir, "config", "branch.main.remote", "https://example.com/a.git")
	runGit(t, dir, "config", "branch.a.b.pushRemote", "short:b")
	runGit(t, dir, "config", "branch.local.remote", ".")
	runGit(t, dir, "config", "branch.old.remote", "gone") // the name of a remote that is not there
	runGit(t, dir, "config", "remote.pushDefault", "git@example.com:c.git")
	runGit(t, dir, "config", "url.https://example.com/.insteadOf", "short:")
	want := []string{"https://example.com/a.git", "https://example.com/b", "git@example.com:c.git"}
	got, err := Remotes(ctx, dir)
	slices.Sort(got)
	slices.Sort(want)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Remotes = %q, %v; want %q", got, err, want)
	}
	// The name of a remote is no URL, also when it has a slash.
	runGit(t, dir, "remote", "add", "team/fork", "https://example.com/a.git")
	runGit(t, dir, "config", "branch.fork.remote", "team/fork")
	got, err = Remotes(ctx, dir)
	slices.Sort(got)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("with a remote: %q, %v; want %q", got, err, want)
	}
}

func TestRemotesOutsideARepositoryAreNone(t *testing.T) {
	requireGit(t)
	if got, err := Remotes(context.Background(), t.TempDir()); err != nil || len(got) != 0 {
		t.Errorf("Remotes = %q, %v", got, err)
	}
}

// A repository git cannot read is not one without remotes.
func TestRemotesOfABrokenRepositoryIsAnError(t *testing.T) {
	requireGit(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /nowhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "docs")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := Remotes(context.Background(), sub); err == nil {
		t.Errorf("Remotes = %q, want an error", got)
	}
}

// What git reads from the environment, as in a hook, names another
// repository; the remotes are still those of dir's.
func TestRemotesAreTheFoldersWhateverTheEnvironmentNames(t *testing.T) {
	ctx := context.Background()
	dir, other, outside := newRepo(t), newRepo(t), t.TempDir()
	runGit(t, dir, "remote", "add", "origin", "https://example.com/a.git")
	runGit(t, dir, "config", "branch.main.remote", "https://example.com/b.git")
	runGit(t, other, "remote", "add", "origin", "https://example.com/other.git")
	gitDir := filepath.Join(other, ".git")
	for name, env := range map[string]map[string]string{
		"GIT_DIR":        {"GIT_DIR": gitDir},
		"all of a hook":  {"GIT_DIR": gitDir, "GIT_WORK_TREE": other, "GIT_INDEX_FILE": filepath.Join(gitDir, "index")},
		"GIT_COMMON_DIR": {"GIT_COMMON_DIR": gitDir},
		"GIT_CONFIG":     {"GIT_CONFIG": filepath.Join(gitDir, "config")},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range env {
				t.Setenv(k, v)
			}
			want := []string{"https://example.com/a.git", "https://example.com/b.git"}
			if got, err := Remotes(ctx, dir); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("Remotes = %q, %v; want %q", got, err, want)
			}
			// Files outside any repository may be tracked by the one GIT_DIR
			// names (a home folder's dotfiles): that is not known.
			if _, err := Remotes(ctx, outside); (err != nil) != (env["GIT_DIR"] != "") {
				t.Errorf("outside a repository: error = %v", err)
			}
		})
	}
}
