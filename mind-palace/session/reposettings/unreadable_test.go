//go:build unix

package reposettings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The folder of the copies is named as a folder, and no file in it that nobody has seen.
func TestAFolderOfCopiesThatCannotBeReadIsNamed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the mode of a folder does not stop a look")
	}
	id := Identity{Server: "https://a.example", Credential: "one"}
	for name, mode := range map[string]os.FileMode{"not listed": 0, "listed, and not entered": 0o400} {
		t.Run(name, func(t *testing.T) {
			s := Store{Dir: t.TempDir()}
			if err := s.write("a", Copy{Identity: id, LastAnswered: time.Now()}); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(s.Dir, copiesName)
			if err := os.Chmod(dir, mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			_, strictest := s.Strictest(filepath.Join(s.Dir, "config.json"), id)
			for what, err := range map[string]error{"Strictest": strictest, "a copy that is there": s.Unreadable("a"), "one that is not": s.Unreadable("b")} {
				if unreadable, ok := errors.AsType[*Unreadable](err); !ok || unreadable.File != "repositories" || Lasts(err) != nil {
					t.Errorf("%s: %v, want an Unreadable of the folder, which does not last", what, err)
					continue
				}
				text := err.Error()
				if !strings.Contains(text, "the folder repositories cannot be read (permission denied)") || !strings.Contains(text, "make the folder this user's again") ||
					strings.Contains(text, ".json") || strings.Contains(text, "remove the file") || strings.Contains(text, s.Dir) {
					t.Errorf("%s: %s", what, text)
				}
			}
		})
	}
}

// A name that is too long for a file is one that no copy has.
func TestACopyThatCannotHaveItsNameIsNotThere(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := s.write("a", Copy{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Unreadable(strings.Repeat("a", 300)); err != nil {
		t.Errorf("Unreadable = %v, want none", err)
	}
}
