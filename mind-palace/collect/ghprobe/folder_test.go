package ghprobe

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// gh asks git which repository it is in. That is Root's, whatever GIT_DIR
// names; GH_REPO, which a person sets for gh, still reaches it.
func TestProbeIgnoresTheRepositoryInTheEnvironment(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := func(origin string) string {
		dir := t.TempDir()
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", origin}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		return dir
	}
	dir, other := repo("https://example.com/mine.git"), repo("https://example.com/other.git")

	bin := t.TempDir()
	script := "#!/bin/sh\necho \"$(git remote get-url origin) $GH_REPO\"\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_REPO", "acme/chosen")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)

	got := Probe{Root: dir}.GH(context.Background(), []string{"pr", "view"}, 0)
	if want := "https://example.com/mine.git acme/chosen"; got != want {
		t.Errorf("gh saw %q, want %q", got, want)
	}
}
