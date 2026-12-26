package redact_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

func TestRealPathsFollowSymlinks(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(base, "real"), filepath.Join(base, "link")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	paths, _ := redact.NewPaths([]string{link, filepath.Join(link, "a*", "b"), "/none/x", filepath.Join(link, "gone")})
	want := append(slices.Clone(paths), real, filepath.Join(real, "a*", "b"), filepath.Join(real, "gone"))
	if got := paths.Real(); !slices.Equal(got, want) {
		t.Errorf("Real = %v, want %v", got, want)
	}
}
