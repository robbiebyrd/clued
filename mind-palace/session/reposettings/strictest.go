package reposettings

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// Strictest is the configuration for data of which nothing tells the repository: that of
// the machine, as Effective has it, with the most care that any copy of the login id asks
// for. It masks at capture when one does, with the patterns of all, and leaves out content,
// links and the code sync, when one does, and the files that any keeps out of the code sync.
// The largest file for that is the smallest of all. A copy counts whether or not its checkout
// has a yes, and after its Lifetime, as its values that tighten do; so does one of Unkept. The
// excluded folders are the machine's own and those of Folders. The error, an Unreadable, is
// for a copy, the folder of them, or the folders, that cannot be read: there could be more to
// ask for.
func (s Store) Strictest(configPath string, id Identity) (session.Config, error) {
	if err := s.checkDir(); err != nil {
		return session.Config{}, err
	}
	files, err := os.ReadDir(filepath.Join(s.Dir, copiesName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return session.Config{}, unreadableCopies(err)
	}
	folders, err := s.Folders(id)
	if err != nil {
		return session.Config{}, err
	}
	slugs := slices.Collect(maps.Keys(s.Unkept.all()))
	for _, file := range files {
		if slug, is := strings.CutSuffix(file.Name(), ".json"); is { // else one that is being written
			slugs = append(slugs, slug)
		}
	}
	slices.Sort(slugs) // one that could not be written can have an older copy on disk
	var strictest []setting
	var patterns, globs []string
	var fileBytes int64 // the smallest, 0 for none
	for _, slug := range slices.Compact(slugs) {
		c, err := s.read(slug)
		if errors.Is(err, fs.ErrNotExist) {
			continue // it went away
		}
		if err != nil {
			// What it asks for was not read, also when a second look, for what to name, finds it
			// renewed.
			if err = s.Unreadable(slug); err == nil {
				err = unreadableCopy(slug)
			}
			return session.Config{}, err
		}
		if c.Identity != id || c.LastAnswered.IsZero() {
			continue
		}
		for _, set := range c.Answer.accepted("") {
			switch v := set.value.(type) {
			case bool:
				if name := set.key.Name; name == "redactAtCapture" && v || (name == "captureContent" || name == "captureLinks" || name == "codeSync") && !v {
					strictest = append(strictest, set)
				}
			case int64:
				if set.key.Name == "codeSyncMaxFileBytes" && (fileBytes == 0 || v < fileBytes) {
					fileBytes = v
				}
			case []string:
				switch set.key.Name {
				case "redactPatterns":
					patterns = append(patterns, v...)
				case "codeSyncExclude":
					globs = append(globs, v...)
				}
			}
		}
	}
	cfg := session.LoadConfigWith(configPath, func(cfg *session.Config) {
		layer(strictest)(cfg)
		cfg.RedactPatterns = joined(cfg.RedactPatterns, patterns)
		cfg.CodeSyncExclude = joined(cfg.CodeSyncExclude, globs)
		own := cfg.CodeSyncMaxFileBytes
		if own <= 0 {
			own = session.DefaultCodeSyncMaxFileBytes
		}
		if fileBytes > 0 && fileBytes < own {
			cfg.CodeSyncMaxFileBytes = fileBytes
		}
	})
	cfg.ExcludePaths = JoinFolders(cfg.ExcludePaths, folders)
	return cfg, nil
}

// joined is own, and after it what it lacks of more.
func joined(own, more []string) []string {
	own = slices.Clip(own)
	for _, entry := range more {
		if !slices.Contains(own, entry) {
			own = append(own, entry)
		}
	}
	return own
}

// read is Read that tells a copy which is not there, fs.ErrNotExist, from one that
// cannot be read. A later one of Unkept comes before both, and so does one that is InHand
// unless the one on disk is of a later fetch.
func (s Store) read(slug string) (Copy, error) {
	c, err := s.readFile(slug)
	if unkept, has := s.Unkept.all()[slug]; has && (err != nil || unkept.Fetch > c.Fetch || unkept.InHand && unkept.Fetch == c.Fetch) {
		return unkept, nil
	}
	return c, err
}

func (s Store) readFile(slug string) (Copy, error) {
	if !session.SafeID(slug) {
		return Copy{}, fmt.Errorf("the project slug %q is no safe file name", slug)
	}
	if err := s.checkDir(); err != nil {
		return Copy{}, err
	}
	data, err := os.ReadFile(s.Path(slug))
	if err != nil {
		return Copy{}, err
	}
	return decodeCopy(data)
}
