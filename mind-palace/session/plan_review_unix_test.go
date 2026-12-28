//go:build unix

package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlanReviewKeyFileMode(t *testing.T) {
	cleanEnv(t)
	mode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	// writeConfig writes 0644: storing a key tightens it.
	path := writeConfig(t, t.TempDir(), "config.json", `{"port":1}`)
	for _, p := range []string{path, filepath.Join(t.TempDir(), "data", "config.json")} {
		if err := SetPlanReviewKey(p, "openai", fakeKey); err != nil {
			t.Fatal(err)
		}
		if m := mode(p); m != 0o600 {
			t.Errorf("mode after set = %o", m)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
		if removed, err := RemovePlanReviewKey(p, "openai"); err != nil || !removed {
			t.Fatalf("remove = %t, %v", removed, err)
		}
		if m := mode(p); m != 0o600 {
			t.Errorf("mode after remove = %o", m)
		}
	}
}
