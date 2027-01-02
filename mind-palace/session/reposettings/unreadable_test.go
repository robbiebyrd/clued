//go:build unix

package reposettings

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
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
				if !strings.Contains(text, "the folder repositories cannot be read (permission denied)") || !strings.Contains(text, "make the files "+lockName+" and "+numberName+" beside it this user's again and then the folder, or remove all three in that order") ||
					strings.Contains(text, ".json") || strings.Contains(text, "remove the file") || strings.Contains(text, s.Dir) {
					t.Errorf("%s: %s", what, text)
				}
			}
		})
	}
}

// The file that is in the way is named, and not the folder, which is this user's.
func TestAFileOfAnotherUserIsNamed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the mode of a file does not stop a look")
	}
	for _, name := range []string{lockName, numberName} {
		t.Run(name, func(t *testing.T) {
			s := Store{Dir: t.TempDir()}
			if _, err := s.Begin(t.Context()); err != nil { // makes both
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Join(s.Dir, name), 0); err != nil {
				t.Fatal(err)
			}
			_, err := s.Begin(t.Context())
			if want := name + " cannot be written (permission denied), " + noFetch; Lasts(err) == nil || err.Error() != want {
				t.Errorf("Begin = %v\nwant %s, which lasts", err, want)
			}
			// Where the folder is in the way too, that comes first.
			if err := os.Chmod(s.Dir, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(s.Dir, 0o700) })
			if _, err := s.Begin(t.Context()); err == nil || !strings.HasPrefix(err.Error(), "the folder of the clued config file cannot be written") {
				t.Errorf("Begin = %v, want the folder", err)
			}
		})
	}
}

// Without the file it is the folder that lets none be made.
func TestAFolderThatTakesNoFileIsNamed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the mode of a folder does not stop a write")
	}
	for name, before := range map[string]func(s Store) error{
		"no file yet":      func(Store) error { return nil },
		"both files there": func(s Store) error { _, err := s.Begin(t.Context()); return err },
		"the number absent": func(s Store) error {
			_, err := s.Begin(t.Context())
			return errors.Join(err, os.Remove(filepath.Join(s.Dir, numberName)))
		},
	} {
		s := Store{Dir: t.TempDir()}
		if err := before(s); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(s.Dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(s.Dir, 0o700) })
		if _, err := s.Begin(t.Context()); Lasts(err) == nil || !strings.HasPrefix(err.Error(), "the folder of the clued config file cannot be written (permission denied)") {
			t.Errorf("%s: Begin = %v, want the folder", name, err)
		}
	}
}

// A copy that another hook renews between two looks at it: the first one finds it damaged, and
// the second one good. What it asks for was not read, so the data waits.
func TestTheStrictestNeverLeavesOutACopyThatItCouldNotRead(t *testing.T) {
	id := Identity{Server: "https://a.example", Credential: "one"}
	s := Store{Dir: t.TempDir()}
	settings := map[string]Setting{"redactPatterns": {Entries: []Entry{{Value: "CUSTOMER-[0-9]+", From: FromProject}}}}
	if err := s.write("a", Copy{Identity: id, Fetch: 1, LastAnswered: time.Now(), Answer: Answer{Settings: settings}}); err != nil {
		t.Fatal(err)
	}
	renewed := filepath.Join(s.Dir, "renewed")
	if err := os.Rename(s.Path("a"), renewed); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(s.Path("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	written := make(chan error, 1)
	go func() {
		pipe, err := os.OpenFile(s.Path("a"), os.O_WRONLY, 0) // waits for the first look
		if err == nil {
			err = os.Rename(renewed, s.Path("a")) // there before that look ends
			_, failed := pipe.WriteString("damaged")
			err = errors.Join(err, failed, pipe.Close())
		}
		written <- err
	}()
	cfg, err := s.Strictest(filepath.Join(s.Dir, "config.json"), id)
	if failed := <-written; failed != nil {
		t.Fatal(failed)
	}
	if unreadable, ok := errors.AsType[*Unreadable](err); !ok || unreadable.File != "repositories/a.json" {
		t.Errorf("Strictest = patterns %q, %v; want it to wait for the copy", cfg.RedactPatterns, err)
	}
	// The next look has it.
	if cfg, err = s.Strictest(filepath.Join(s.Dir, "config.json"), id); err != nil || !slices.Contains(cfg.RedactPatterns, "CUSTOMER-[0-9]+") {
		t.Errorf("Strictest = patterns %q, %v; want those of the copy", cfg.RedactPatterns, err)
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
