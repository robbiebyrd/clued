package fingerprint

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// maxRefDepth bounds how many symbolic references are followed.
const maxRefDepth = 5

// maxConfigDepth bounds nested config includes.
const maxConfigDepth = 10

// afterPackedSnapshot, when set (tests only), runs between the first read of
// packed-refs and the loose reads, where `git pack-refs` can run.
var afterPackedSnapshot func()

// environment variables that make git look somewhere other than the
// directory walk below, or change the configuration it reads, in ways the
// files do not show.
var gitEnvOverrides = []string{
	"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_NAMESPACE",
	"GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS", "GIT_REPLACE_REF_BASE",
	"GIT_GRAFT_FILE", "GIT_SHALLOW_FILE", "GIT_CEILING_DIRECTORIES",
	"GIT_DISCOVERY_ACROSS_FILESYSTEM",
}

// Git fingerprints what the repository's context reports are made of: the
// current branch (HEAD), the default branch as gitinfo.DefaultBranchWith
// resolves it (refs/remotes/origin/HEAD, else a local main or master) and
// the refs they name, the configuration that holds the origin URL (the
// repository's, the worktree's, the user's and the system's, with every
// file they include), and the shallow and replacement state that changes
// what `git log` and `git diff <default>...HEAD` print. Edits to the
// worktree and the index are not part of it. Outside a repository the
// fingerprint is a constant with ok == true.
//
// ok is false for what the fingerprint cannot see: an environment that
// redirects git, a reftable or otherwise unknown ref layout, a bare
// repository, a symbolic ref deeper than maxRefDepth, unreadable files.
func Git(root string) (sum string, ok bool) {
	for _, name := range gitEnvOverrides {
		if _, set := os.LookupEnv(name); set {
			return "", false
		}
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	gitDir, common, found, ok := locate(abs)
	if !ok {
		return "", false
	}
	if !found {
		return Join("git", "no repository"), true
	}
	r := &refReader{gitDir: gitDir, common: common}
	if r.packed, r.packedRaw, ok = readPacked(common); !ok {
		return "", false
	}
	if afterPackedSnapshot != nil {
		afterPackedSnapshot()
	}

	parts := []string{"git"}
	cfgParts, ok := configParts(gitDir, common)
	if !ok {
		return "", false
	}
	parts = append(parts, cfgParts...)

	for _, p := range []string{"shallow", "info/grafts"} {
		part, ok := fileState(filepath.Join(common, filepath.FromSlash(p)))
		if !ok {
			return "", false
		}
		parts = append(parts, p, part)
	}
	// Replacement refs change what log and diff print; none is the norm.
	switch entries, err := os.ReadDir(filepath.Join(common, "refs", "replace")); {
	case err == nil && len(entries) > 0:
		return "", false
	case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
		return "", false
	}
	for name := range r.packed {
		if strings.HasPrefix(name, "refs/replace/") {
			return "", false
		}
	}

	names := []string{"HEAD", "refs/remotes/origin/HEAD", "refs/heads/main", "refs/heads/master"}
	originHead, ok := r.resolve("refs/remotes/origin/HEAD")
	if !ok {
		return "", false
	}
	if target := originHead.target; strings.HasPrefix(target, "refs/remotes/origin/") {
		def := strings.TrimPrefix(target, "refs/remotes/origin/")
		names = append(names, "refs/heads/"+def, target)
	}
	for _, name := range names {
		st, ok := r.resolve(name)
		if !ok {
			return "", false
		}
		parts = append(parts, name, st.String())
	}
	// git reads a loose ref first and packed-refs after a miss, and
	// `git pack-refs` writes packed-refs before it removes the loose files.
	// If packed-refs moved while the refs were read, a loose miss may have
	// been answered from the old snapshot.
	if _, again, ok := readPacked(common); !ok || again != r.packedRaw {
		return "", false
	}
	return Join(parts...), true
}

// locate finds the git directory of the worktree that holds dir and the
// directory it shares refs and config with.
func locate(dir string) (gitDir, common string, found, ok bool) {
	for d := dir; ; {
		dotGit := filepath.Join(d, ".git")
		info, err := os.Lstat(dotGit)
		switch {
		case err == nil && info.IsDir():
			gd, ok := commonOf(dotGit)
			return dotGit, gd, true, ok
		case err == nil && info.Mode().IsRegular():
			raw, err := os.ReadFile(dotGit)
			if err != nil {
				return "", "", false, false
			}
			line, _, _ := strings.Cut(string(raw), "\n")
			target, isGitdir := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
			target = strings.TrimSpace(target)
			if !isGitdir || target == "" {
				return "", "", false, false
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(d, filepath.FromSlash(target))
			}
			gd, ok := commonOf(filepath.Clean(target))
			return filepath.Clean(target), gd, true, ok
		case err == nil:
			return "", "", false, false
		case !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return "", "", false, false
		}
		// A bare repository, or a directory inside a git dir, is a
		// repository without a .git entry.
		if isGitDirShape(d) {
			return "", "", false, false
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", "", false, true
		}
		d = parent
	}
}

func isGitDirShape(d string) bool {
	for _, n := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(d, n)); err != nil {
			return false
		}
	}
	return true
}

// commonOf returns the directory shared by every worktree of gitDir: the
// one its commondir file names, else gitDir itself.
func commonOf(gitDir string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if errors.Is(err, fs.ErrNotExist) {
		return gitDir, true
	}
	if err != nil {
		return "", false
	}
	p := strings.TrimSpace(string(raw))
	if p == "" {
		return "", false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(gitDir, filepath.FromSlash(p))
	}
	return filepath.Clean(p), true
}

// fileState is the content of a file as a part, "missing" when it does not
// exist; ok is false when it exists and cannot be read.
func fileState(path string) (string, bool) {
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		return "content:" + string(b), true
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return "missing", true
	default:
		return "", false
	}
}

// configParts returns the content of every configuration file that can
// hold remote.origin.url or rewrite it, and refuses a ref layout other
// than loose files plus packed-refs.
func configParts(gitDir, common string) ([]string, bool) {
	var files []string
	if v, set := os.LookupEnv("GIT_CONFIG_SYSTEM"); set {
		files = append(files, v)
	} else {
		off, ok := envBool("GIT_CONFIG_NOSYSTEM")
		if !ok {
			return nil, false
		}
		if !off {
			files = append(files, "/etc/gitconfig")
		}
	}
	if v, set := os.LookupEnv("GIT_CONFIG_GLOBAL"); set {
		files = append(files, v)
	} else {
		xdg := os.Getenv("XDG_CONFIG_HOME")
		home, _ := os.UserHomeDir()
		if xdg == "" && home != "" {
			xdg = filepath.Join(home, ".config")
		}
		if xdg != "" {
			files = append(files, filepath.Join(xdg, "git", "config"))
		}
		if home != "" {
			files = append(files, filepath.Join(home, ".gitconfig"))
		}
	}
	files = append(files, filepath.Join(common, "config"), filepath.Join(gitDir, "config.worktree"))

	var parts []string
	for _, f := range files {
		if f == "" {
			continue
		}
		var ok bool
		if parts, ok = addConfig(parts, f, 0); !ok {
			return nil, false
		}
	}
	return parts, true
}

// envBool reads an environment variable the way git does: unset, empty,
// false, no, off and an integer equal to zero are false; true, yes, on and
// any other integer are true. ok is false for any other value.
func envBool(name string) (val, ok bool) {
	v := strings.ToLower(os.Getenv(name))
	switch v {
	case "", "false", "no", "off":
		return false, true
	case "true", "yes", "on":
		return true, true
	}
	factor := int64(1)
	if n := len(v); n > 0 && strings.ContainsRune("kmg", rune(v[n-1])) {
		factor = map[byte]int64{'k': 1 << 10, 'm': 1 << 20, 'g': 1 << 30}[v[n-1]]
		v = v[:n-1]
	}
	// Go's base-0 parse also takes 0o and 0b prefixes and underscores, which
	// git's strtoimax does not.
	if strings.Contains(v, "_") || strings.HasPrefix(strings.TrimLeft(v, "+-"), "0o") ||
		strings.HasPrefix(strings.TrimLeft(v, "+-"), "0b") {
		return false, false
	}
	n, err := strconv.ParseInt(v, 0, 64)
	if err != nil || n > math.MaxInt32 || n < math.MinInt32 {
		return false, false
	}
	// git range-checks the value as a 32-bit integer after the factor.
	n *= factor
	if n > math.MaxInt32 || n < math.MinInt32 {
		return false, false
	}
	return n != 0, true
}

// configValue reads the value of a config line the mini-parser fully
// understands: one bare or one double-quoted string, then optionally a
// comment. Backslash escapes, quotes anywhere else and an unterminated
// quote are not understood (ok == false).
func configValue(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		end := strings.Index(s[1:], `"`)
		if end < 0 {
			return "", false
		}
		val, rest := s[1:1+end], strings.TrimSpace(s[2+end:])
		if strings.Contains(val, `\`) || (rest != "" && rest[0] != ';' && rest[0] != '#') {
			return "", false
		}
		return val, true
	}
	if i := strings.IndexAny(s, ";#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, `"\`) {
		return "", false
	}
	return s, true
}

// addConfig appends a config file's content and, recursively, the files it
// includes. Every include is hashed whether or not its condition applies:
// that can only cost a cache miss.
func addConfig(parts []string, path string, depth int) ([]string, bool) {
	if depth > maxConfigDepth {
		return nil, false
	}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return append(parts, "config", path, "missing"), true
	case err != nil:
		return nil, false
	}
	parts = append(parts, "config", path, string(b))
	section := ""
	// git skips a UTF-8 byte order mark at the start of a config file.
	text := strings.TrimPrefix(string(b), "\xEF\xBB\xBF")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		// A backslash at the end of a line joins it to the next one, which
		// moves keys between sections; the line model below cannot follow.
		if strings.HasSuffix(line, `\`) && !strings.HasPrefix(line, ";") && !strings.HasPrefix(line, "#") {
			return nil, false
		}
		if strings.HasPrefix(line, "[") {
			// "[include] path = x" on one line is legal. A "]" inside a
			// quoted subsection would end the header early here.
			if strings.Contains(line, `"`) && strings.Count(line, "]") > 1 {
				return nil, false
			}
			i := strings.Index(line, "]")
			if i < 0 {
				return nil, false
			}
			section = strings.ToLower(line[:i+1])
			line = strings.TrimSpace(line[i+1:])
			if strings.HasPrefix(line, "[") { // a second section on the line
				return nil, false
			}
		}
		key, val, hasVal := strings.Cut(line, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		if section == "[extensions]" && key == "refstorage" && hasVal {
			if val, ok := configValue(val); !ok || !strings.EqualFold(val, "files") {
				return nil, false
			}
		}
		if strings.HasPrefix(section, "[include") && key == "path" && hasVal {
			inc, ok := configValue(val)
			if !ok || inc == "" || strings.HasPrefix(inc, "%(") || (strings.HasPrefix(inc, "~") && !strings.HasPrefix(inc, "~/")) {
				return nil, false
			}
			switch {
			case strings.HasPrefix(inc, "~/"):
				home, err := os.UserHomeDir()
				if err != nil {
					return nil, false
				}
				inc = filepath.Join(home, inc[2:])
			case !filepath.IsAbs(inc):
				inc = filepath.Join(filepath.Dir(path), filepath.FromSlash(inc))
			}
			if parts, ok = addConfig(parts, inc, depth+1); !ok {
				return nil, false
			}
		}
	}
	return parts, true
}

// readPacked reads packed-refs into name -> object id. A missing file is an
// empty set.
func readPacked(common string) (refs map[string]string, raw string, ok bool) {
	b, err := os.ReadFile(filepath.Join(common, "packed-refs"))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, "", true
	}
	if err != nil {
		return nil, "", false
	}
	refs = map[string]string{}
	for _, line := range bytes.Split(b, []byte("\n")) {
		s := strings.TrimRight(string(line), "\r")
		if s == "" || s[0] == '#' || s[0] == '^' {
			continue
		}
		id, name, ok := strings.Cut(s, " ")
		if !ok || !isObjectID(id) || name == "" {
			return nil, "", false
		}
		refs[name] = id
	}
	return refs, string(b), true
}

func isObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

type refReader struct {
	gitDir, common string
	packed         map[string]string
	packedRaw      string
}

// refState is where a reference ends: the chain of names it went through,
// the last name (the target of a symbolic reference), and the object id,
// "" for a reference that does not exist.
type refState struct {
	chain  []string
	target string
	id     string
}

func (s refState) String() string {
	return Join(append(append([]string{}, s.chain...), "id", s.id)...)
}

// resolve follows name through symbolic references. A missing reference is
// a valid state; ok is false past maxRefDepth, for an unreadable or
// malformed file, or for a name that is not a safe reference name.
func (r *refReader) resolve(name string) (st refState, ok bool) {
	for depth := 0; depth <= maxRefDepth; depth++ {
		raw, found, ok := r.loose(name)
		if !ok {
			return refState{}, false
		}
		st.chain = append(st.chain, name)
		st.target = name
		if !found {
			if id, has := r.packed[name]; has {
				st.id = id
			}
			return st, true
		}
		raw = strings.TrimSpace(raw)
		if target, symbolic := strings.CutPrefix(raw, "ref:"); symbolic {
			name = strings.TrimSpace(target)
			if !strings.HasPrefix(name, "refs/") {
				return refState{}, false
			}
			continue
		}
		if !isObjectID(raw) {
			return refState{}, false
		}
		st.id = raw
		return st, true
	}
	return refState{}, false
}

// loose reads a reference stored as a file.
func (r *refReader) loose(name string) (content string, found, ok bool) {
	if !safeRefName(name) {
		return "", false, false
	}
	base := r.common
	if name == "HEAD" || perWorktree(name) {
		base = r.gitDir
	}
	local := filepath.FromSlash(name)
	if !filepath.IsLocal(local) {
		return "", false, false
	}
	path := filepath.Join(base, local)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return "", false, true
	case err != nil:
		return "", false, false
	case info.IsDir():
		return "", false, true
	case !info.Mode().IsRegular():
		return "", false, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false, false
	}
	return string(b), true, true
}

func perWorktree(name string) bool {
	for _, p := range []string{"refs/bisect/", "refs/worktree/", "refs/rewritten/"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// safeRefName accepts HEAD and names git itself would accept: under refs/,
// no empty, dot-leading or ".." component (which also keeps reftable's
// ".invalid" placeholder out), no backslash or control character.
func safeRefName(name string) bool {
	if name == "HEAD" {
		return true
	}
	if !strings.HasPrefix(name, "refs/") {
		return false
	}
	for _, c := range name {
		if c < ' ' || c == 0x7f || c == '\\' {
			return false
		}
	}
	for _, comp := range strings.Split(name, "/") {
		if comp == "" || comp[0] == '.' {
			return false
		}
	}
	return true
}
