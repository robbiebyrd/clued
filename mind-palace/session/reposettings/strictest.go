package reposettings

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// Strictest is the configuration for data of which nothing tells the repository: that of
// the machine, as Effective has it, with the most care that any copy of the login id asks
// for. It masks at capture when one does, with the patterns of all, and leaves out content,
// and links, when one does. A copy counts whether or not its checkout has a yes, and after
// its Lifetime, as its values that tighten do. The excluded folders are the machine's own
// and those of Folders. The error, which names no project, is for a copy, or the folders,
// that cannot be read: there could be more to ask for.
func (s Store) Strictest(configPath string, id Identity) (session.Config, error) {
	if err := s.checkDir(); err != nil {
		return session.Config{}, err
	}
	files, err := os.ReadDir(filepath.Join(s.Dir, copiesName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return session.Config{}, errors.New("the copies of the repository settings cannot be listed")
	}
	folders, err := s.Folders(id)
	if err != nil {
		return session.Config{}, err
	}
	var strictest []setting
	var patterns []string
	for _, file := range files {
		slug, is := strings.CutSuffix(file.Name(), ".json")
		if !is {
			continue // one that is being written
		}
		c, err := s.read(slug)
		if errors.Is(err, fs.ErrNotExist) {
			continue // it went away
		}
		if err != nil {
			return session.Config{}, errors.New("a copy of the settings of a repository cannot be read")
		}
		if c.Identity != id || c.LastAnswered.IsZero() {
			continue
		}
		for _, set := range c.Answer.accepted("") {
			switch v := set.value.(type) {
			case bool:
				if name := set.key.Name; name == "redactAtCapture" && v || (name == "captureContent" || name == "captureLinks") && !v {
					strictest = append(strictest, set)
				}
			case []string:
				if set.key.Name == "redactPatterns" {
					patterns = append(patterns, v...)
				}
			}
		}
	}
	cfg := session.LoadConfigWith(configPath, func(cfg *session.Config) {
		layer(strictest)(cfg)
		for _, p := range patterns {
			if !slices.Contains(cfg.RedactPatterns, p) {
				cfg.RedactPatterns = append(slices.Clip(cfg.RedactPatterns), p)
			}
		}
	})
	cfg.ExcludePaths = JoinFolders(cfg.ExcludePaths, folders)
	return cfg, nil
}

// read is Read that tells a copy which is not there, fs.ErrNotExist, from one that
// cannot be read.
func (s Store) read(slug string) (Copy, error) {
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
