package reposettings_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/codefilter"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// What Check passes is used as it was meant by the code that reads the key.
func TestWhatCheckPassesItsConsumerReads(t *testing.T) {
	good := accepted(t)
	root := t.TempDir()

	for _, entry := range checked(t, "excludePaths", good["excludePaths"]) {
		if entry.From == reposettings.FromPolicy { // no path of the repository
			continue
		}
		joined := filepath.Join(root, filepath.FromSlash(strings.TrimSpace(entry.Value)))
		paths, errs := redact.NewPaths([]string{joined})
		if len(paths) != 1 || len(errs) > 0 {
			t.Errorf("redact.NewPaths of %q = %q, %v; want one pattern", entry.Value, paths, errs)
			continue
		}
		if paths[0] != root && !strings.HasPrefix(paths[0], root+string(filepath.Separator)) {
			t.Errorf("excludePaths entry %q names %q, outside %q", entry.Value, paths[0], root)
		}
	}
	for _, entry := range checked(t, "codeSyncExclude", good["codeSyncExclude"]) {
		globs, errs := codefilter.NewExcludes([]string{entry.Value})
		if len(globs) != 1 || len(errs) > 0 || strings.HasPrefix(globs[0], "/") {
			t.Errorf("codefilter.NewExcludes of %q = %q, %v; want one glob without a slash at its start", entry.Value, globs, errs)
		}
	}
	for _, setting := range good["primeTemplate"] {
		if err := reposettings.Check("primeTemplate", setting); err != nil {
			t.Errorf("Check: %v", err)
		}
		var name string
		if err := json.Unmarshal(setting.Value, &name); err != nil {
			t.Fatal(err)
		}
		if got := (session.Config{PrimeTemplate: name}).PrimeTemplateName(); got != name {
			t.Errorf("the template %q is read as %q", name, got)
		}
	}

	for key, refused := range map[string][]string{"excludePaths": climbingPaths, "codeSyncExclude": slashedGlobs} {
		for _, entry := range refused {
			if err := reposettings.Check(key, entries(entry)); err == nil {
				t.Errorf("Check(%q) of %q = nil", key, entry)
			}
		}
	}
}

// checked is every entry of the settings of a joined list, each of which Check
// passes.
func checked(t *testing.T, key string, settings []reposettings.Setting) []reposettings.Entry {
	t.Helper()
	var all []reposettings.Entry
	for _, s := range settings {
		if err := reposettings.Check(key, s); err != nil {
			t.Errorf("Check(%q): %v", key, err)
		}
		all = append(all, s.Entries...)
	}
	if len(all) == 0 {
		t.Fatalf("no entry of %q to read", key)
	}
	return all
}
