package redact

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
)

// ErrFolderUntold means that it cannot be told whether a folder is excluded: its
// file system does not say where the symlinks of its name lead.
var ErrFolderUntold = codex.ErrFolderUntold

// FolderRule is the rule of excludePaths for the folders of this machine, as they are
// named or as their symlinks lead; nil when there are no patterns. It is that of a
// store with LocalFolders: a folder can be a file: address, one that cannot be decoded
// counts as excluded, and the error is ErrFolderUntold. Bad patterns are reported where
// the store is opened.
func FolderRule(patterns []string) *codex.FolderRule {
	var paths Paths
	var places []int
	for i, pattern := range patterns {
		if good, _ := NewPaths([]string{pattern}); len(good) > 0 {
			paths, places = append(paths, good...), append(places, i)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	rule := localRule(paths)
	return &codex.FolderRule{
		Judge:      func(ctx context.Context, dir string) (bool, error) { return rule.covers(ctx, false, dir) },
		Unresolved: func() string { return rule.unresolved(places) },
	}
}

// Rule is the store's own rule, as FolderRule. Its places are those of the good
// patterns.
func (s *Store) Rule() *codex.FolderRule {
	rule := &codex.FolderRule{Judge: s.JudgeFolder}
	if s.local != nil {
		rule.Unresolved = func() string { return s.local.unresolved(nil) }
	}
	return rule
}

var (
	rulesMu sync.Mutex
	rules   = map[string]*localPaths{}
)

// localRule is the one localPaths of this process for the patterns: what the store
// judges and what the gates keep of it has to go by the same resolved ones.
func localRule(patterns Paths) *localPaths {
	key := strings.Join(patterns, "\x00")
	rulesMu.Lock()
	defer rulesMu.Unlock()
	if rules[key] == nil {
		rules[key] = &localPaths{written: patterns, open: slices.Repeat([]bool{true}, len(patterns))}
	}
	return rules[key]
}

// names reports whether one of the folders is excluded by the name it has.
func (p Paths) names(dirs ...string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		folder, ok := value.Folder(dir)
		return !ok || p.Excludes(folder)
	})
}

// linkedPattern is a pattern after the symlinks of its fixed part: the folder that
// they lead to, by its name, and the glob below it. The two are kept apart because a
// sign of a glob in the name of that folder is none, and Windows cannot escape one.
type linkedPattern struct{ folder, rest string }

// covers reports whether the pattern matches path or a folder above it, as
// Paths.Excludes.
func (p linkedPattern) covers(path string) bool {
	if path == "" {
		return false
	}
	sep := string(filepath.Separator)
	below, is := strings.CutPrefix(strings.TrimSuffix(filepath.Clean(path), sep)+sep, strings.TrimSuffix(p.folder, sep)+sep)
	if !is || p.rest == "" {
		return is
	}
	for below = strings.TrimSuffix(below, sep); below != "" && below != "."; below = filepath.Dir(below) {
		if ok, _ := filepath.Match(p.rest, below); ok {
			return true
		}
	}
	return false
}

// localPaths is the one rule for folders of this machine, for the store
// (LocalFolders) and for what asks before it (FolderRule). It is safe for
// concurrent use.
type localPaths struct {
	written Paths

	mu sync.Mutex
	// linked is the patterns that the symlinks of the written ones make. One stays
	// for the life of the process, also when its link leads elsewhere later.
	linked []linkedPattern
	asked  time.Time
	open   []bool // by the place in written: never resolved. That goes from true to false only
}

// covers reports whether one of the folders is excluded, by its name or by the one
// its symlinks lead to. ErrFolderUntold is for the case that none is as far as it
// is known. What is excluded by name asks the file system nothing.
func (l *localPaths) covers(ctx context.Context, patient bool, dirs ...string) (bool, error) {
	if l.written.names(dirs...) {
		return true, nil
	}
	linked := l.patterns()
	covers := func(dir string) bool {
		return slices.ContainsFunc(linked, func(p linkedPattern) bool { return p.covers(dir) })
	}
	if slices.ContainsFunc(dirs, func(dir string) bool {
		dir, _ = value.Folder(dir)
		return covers(dir)
	}) {
		return true, nil
	}
	var untold error
	for _, dir := range dirs {
		if dir == "" || byName(ctx, dir) {
			continue // names no folder, or none to ask the file system for
		}
		dir, _ = value.Folder(dir)
		clean := filepath.Clean(dir)
		// A ".." after a symlink leads elsewhere when the system resolves it
		// than when it is taken from the name.
		for i, name := range []string{clean, dir} {
			if i == 1 && name == clean {
				continue
			}
			real, told := realpath.Of(ctx, name, patient)
			if !told {
				if untold = ErrFolderUntold; !patient { // one wait is enough
					ended, cancel := context.WithCancel(ctx)
					cancel()
					ctx = ended
				}
			} else if real != clean && (l.written.Excludes(real) || covers(real)) {
				return true, nil
			}
		}
	}
	return false, untold
}

// patterns is linked, of the last second. A pattern whose file system does not
// answer counts by its name only until it does, and holds up one caller, once: a
// share that is away must not stop the capture of all sessions.
func (l *localPaths) patterns() []linkedPattern {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resolve()
	return l.linked
}

func (l *localPaths) resolve() {
	if !l.asked.IsZero() && time.Since(l.asked) < realpath.KeptFor {
		return
	}
	l.asked = time.Now()
	now, cancel := context.WithCancel(context.Background())
	cancel()
	for _, pat := range l.written { // all at once, so that they share the time
		fixed, _ := splitPattern(pat)
		realpath.Of(now, fixed, false)
	}
	for i, pat := range l.written {
		fixed, rest := splitPattern(pat)
		real, told := realpath.Of(context.Background(), fixed, false)
		if !told {
			continue
		}
		if l.open[i] = false; real == filepath.Clean(fixed) {
			continue
		}
		if pat := (linkedPattern{real, rest}); !slices.Contains(l.linked, pat) {
			l.linked = append(l.linked, pat)
		}
	}
}

// unresolved is the patterns that never were resolved, by their places among all.
func (l *localPaths) unresolved(places []int) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resolve()
	if !slices.Contains(l.open, true) {
		return ""
	}
	var out []string
	for i, open := range l.open {
		if open && places != nil {
			i = places[i]
		}
		if open {
			out = append(out, strconv.Itoa(i))
		}
	}
	return strings.Join(out, " ")
}
