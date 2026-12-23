package gitinfo

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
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
