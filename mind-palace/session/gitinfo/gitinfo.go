// Package gitinfo reads facts about the git repository of a working
// directory: the origin and branch, and for code sync the worktree root,
// HEAD, the status, the file list, HEAD's tree, the upstream commit, the
// unpushed paths and the default branch.
//
// The repository is the one dir is in, whatever GIT_DIR and its like name in
// the environment (FolderEnv): git sets them for its hooks, and some tools
// export them.
//
// Every call runs `git -C <dir> …` as argv, never through a shell, bounded
// by a 2 s timeout. Lists are read with -z and split on NUL, so paths with
// spaces, quotes or newlines come back verbatim; they are slash-separated
// and relative to the repository root.
package gitinfo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

const gitTimeout = 2 * time.Second * timescale.Factor

// Origin returns the URL of the "origin" remote of the repository at dir,
// WithoutLogin, or "" when there is none or git fails. A project is named
// after it, so it is the folder's own: GIT_DIR in the environment does not
// change it, and a folder in no repository has none.
func Origin(ctx context.Context, dir string) string {
	origin, _ := LookupOrigin(ctx, dir)
	return origin
}

// LookupOrigin is Origin with an error when it cannot be told whether there is an
// origin, so that a later call may return it. Only git's own word that there is no such
// remote says that there is none, and that no repository is in the folder or above it. Any
// other failure is an error: git did not answer in time, it is not there or too old for
// the question, or it does not accept the repository.
func LookupOrigin(ctx context.Context, dir string) (string, error) {
	// In English, so that its word can be read: the exit code for it is newer.
	out, err := outputWith(ctx, dir, append(FolderEnv(), "LC_ALL=C"), "remote", "get-url", "origin")
	switch {
	case err == nil:
		return WithoutLogin(strings.TrimSpace(string(out))), nil
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "", err
	case strings.Contains(err.Error(), "No such remote 'origin'"), inNoRepository(dir):
		return "", nil
	}
	return "", err
}

// WithoutLogin is a repository's address without the user name and password
// that one with a scheme can have, and a web address without its query and
// fragment. An address behind another one, or behind the name of a remote
// helper (codecommit::https://…), loses its login too. The user name of an ssh
// address stays, as the one of git@host:path does: it is a part of the address.
// The text is taken apart as it is, so an address that url.Parse refuses loses
// its login too.
//
// The path of a file: address stays as it is. In ext::<command> only the
// addresses that the command line holds are looked at: a password that is an
// argument of its own stays.
func WithoutLogin(origin string) string {
	const file = "file"
	if scheme, path, found := strings.Cut(origin, ":"); found && strings.EqualFold(scheme, file) && !strings.HasPrefix(path, "//") {
		return origin
	}
	var out strings.Builder
	web := false
	lastAt := strings.LastIndexByte(origin, '@')
	for rest := origin; ; {
		before, after, found := strings.Cut(rest, "://")
		if end := strings.IndexAny(before, "?#"); web && end >= 0 {
			out.WriteString(before[:end])
			return out.String()
		}
		out.WriteString(before)
		if !found {
			return out.String()
		}
		out.WriteString("://")
		rest = after
		scheme := strings.ToLower(before[strings.LastIndexFunc(before, notInScheme)+1:])
		if scheme == file {
			if !web { // the rest is a path, behind a host that is mostly empty
				host := rest
				if end := strings.IndexAny(rest, `/\`); end >= 0 {
					host = rest[:end]
				}
				rest = rest[strings.LastIndexByte(host, '@')+1:]
				out.WriteString(rest)
				return out.String()
			}
			continue
		}
		web = web || strings.HasSuffix(scheme, "http") || strings.HasSuffix(scheme, "https")

		host := after
		if end := strings.IndexAny(after, "/?#"); end >= 0 {
			host = after[:end]
		}
		at := strings.LastIndexByte(host, '@')
		if at < 0 && !endsInPort(host) {
			// So the colon has a password with a "/", "?" or "#" behind it.
			at = lastAt - (len(origin) - len(after))
		} else if at < 0 && len(host) < len(after) && after[len(host)] != '/' {
			// No repository's address has a "?" or "#" before its path, so a host
			// and a path behind an "@" show that this is a login.
			if path := strings.IndexByte(after, '/'); path >= 0 {
				at = strings.LastIndexByte(after[:path], '@')
			}
		}
		if at < 0 {
			continue
		}
		if strings.Contains(scheme, "ssh") {
			user, _, _ := strings.Cut(after[:at], ":")
			out.WriteString(user + "@")
		}
		rest = after[at+1:]
	}
}

func notInScheme(r rune) bool {
	return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("+-.", r)
}

// endsInPort reports whether what follows the first colon of a host can be a
// port, which may be empty. A host without a colon and an IPv6 address count.
func endsInPort(host string) bool {
	_, port, _ := strings.Cut(host, ":")
	return strings.Trim(port, "0123456789") == "" || strings.HasPrefix(host, "[") || net.ParseIP(host) != nil
}

// Remotes returns the fetch and push URLs of every remote of the repository
// at dir and the URLs its branches use without a named remote (`git push -u
// <url>`), each once, with git's insteadOf rewrites applied. A URL can hold a
// credential: strip it before showing or storing one. A repository without a
// remote and a directory outside any repository have none and no error; an
// error means git failed and nothing is known.
func Remotes(ctx context.Context, dir string) ([]string, error) {
	out, err := output(ctx, dir, "remote", "-v")
	if err != nil {
		if outsideRepository(dir) {
			return nil, nil
		}
		return nil, err
	}
	var names, urls []string
	for _, line := range strings.Split(string(out), "\n") {
		name, rest, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		names = append(names, name)
		// "<url> (fetch)" or "<url> (push)"; a partial clone adds " [<filter>]".
		end := max(strings.LastIndex(rest, " (fetch)"), strings.LastIndex(rest, " (push)"))
		if end >= 0 {
			rest = rest[:end]
		}
		if !slices.Contains(urls, rest) {
			urls = append(urls, rest)
		}
	}
	unnamed, err := unnamedRemotes(ctx, dir)
	if err != nil {
		return nil, err
	}
	for _, u := range unnamed {
		if slices.Contains(names, u) {
			continue
		}
		// Prints the rewritten URL without contacting it.
		out, err := output(ctx, dir, "ls-remote", "--get-url", "--", u)
		if err != nil {
			return nil, err
		}
		if u = strings.TrimSpace(string(out)); !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	return urls, nil
}

// unnamedRemotes returns the values of branch.*.remote, branch.*.pushRemote
// and remote.pushDefault that can be a URL or a path. One without a slash or
// a colon is "." (this repository) or the name of a remote, which may be gone
// or, from the user's own git config, never have been here.
func unnamedRemotes(ctx context.Context, dir string) ([]string, error) {
	out, err := output(ctx, dir, "config", "-z", "--get-regexp", `^(branch\..*\.(remote|pushremote)|remote\.pushdefault)$`)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 { // no such key
			return nil, nil
		}
		return nil, err
	}
	entries, err := splitZ("config", out)
	if err != nil {
		return nil, err
	}
	var values []string
	for _, entry := range entries {
		_, value, _ := strings.Cut(entry, "\n")
		if strings.ContainsAny(value, `/\:`) && !slices.Contains(values, value) {
			values = append(values, value)
		}
	}
	return values, nil
}

// outsideRepository reports that dir is certainly in no repository: neither
// it nor a parent has a .git, and the environment names none, which could be
// the one that tracks dir's files (dotfiles of a home folder).
func outsideRepository(dir string) bool {
	return os.Getenv("GIT_DIR") == "" && inNoRepository(dir)
}

// inNoRepository reports that neither dir nor a parent has a .git or is a bare
// repository. It is false when that cannot be told.
func inNoRepository(dir string) bool {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return false
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) || isBare(dir) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return true
		}
		dir = parent
	}
}

// isBare reports whether dir has what git takes for a repository without a .git.
func isBare(dir string) bool {
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

// Branch returns the checked-out branch of the repository at dir, or ""
// on a detached HEAD, outside a repository, or when git fails.
func Branch(ctx context.Context, dir string) string {
	return run(ctx, dir, "branch", "--show-current")
}

// Root returns the top-level directory of the worktree containing dir, or
// "" outside a repository or when git fails.
func Root(ctx context.Context, dir string) string {
	root, _ := LookupRoot(ctx, dir)
	return root
}

// LookupRoot is Root with git's failure.
func LookupRoot(ctx context.Context, dir string) (string, error) {
	out, err := output(ctx, dir, "rev-parse", "--show-toplevel")
	return strings.TrimSpace(string(out)), err
}

// Head returns the commit HEAD points at (40 hex characters, or 64 in a
// SHA-256 repository), or "" before the first commit, outside a repository
// or when git fails.
func Head(ctx context.Context, dir string) string {
	return run(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
}

// StatusEntry is one path `git status --porcelain` reports.
type StatusEntry struct {
	// Index and Worktree are the X and Y status letters: ' ' unchanged,
	// 'M' modified, 'T' type changed, 'A' added, 'D' deleted, 'R' renamed,
	// 'C' copied, 'U' unmerged, '?' untracked.
	Index, Worktree byte
	// Path is the path in the worktree (the new path of a rename or copy).
	Path string
	// From is the original path of a rename or copy, "" otherwise.
	From string
}

// Untracked reports whether git does not track the path.
func (e StatusEntry) Untracked() bool { return e.Index == '?' }

// Deleted reports whether the path no longer exists in the worktree.
func (e StatusEntry) Deleted() bool {
	return e.Worktree == 'D' || (e.Index == 'D' && e.Worktree == ' ')
}

// StatusPaths returns every changed, staged, unmerged or untracked path of
// the repository at dir (`status --porcelain -z --untracked-files=all`),
// untracked directories expanded to their files. A clean worktree is an
// empty slice; an error means git failed and nothing is known.
func StatusPaths(ctx context.Context, dir string) ([]StatusEntry, error) {
	out, err := runZ(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	return parseStatus(out)
}

func parseStatus(fields []string) ([]StatusEntry, error) {
	entries := make([]StatusEntry, 0, len(fields))
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 || f[2] != ' ' {
			return nil, fmt.Errorf("git status: malformed entry %q", f)
		}
		e := StatusEntry{Index: f[0], Worktree: f[1], Path: f[3:]}
		if isRenameOrCopy(e.Index) || isRenameOrCopy(e.Worktree) {
			i++
			if i >= len(fields) {
				return nil, fmt.Errorf("git status: rename of %q without its source", e.Path)
			}
			e.From = fields[i]
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func isRenameOrCopy(c byte) bool { return c == 'R' || c == 'C' }

// ListFiles returns the tracked and the untracked but not ignored files of
// the repository at dir (`ls-files -z -co --exclude-standard`), each once,
// in git's order. Tracked files deleted from the worktree are still listed.
func ListFiles(ctx context.Context, dir string) ([]string, error) {
	out, err := runZ(ctx, dir, "ls-files", "-z", "-co", "--exclude-standard", "--full-name")
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(out))
	seen := make(map[string]struct{}, len(out))
	for _, p := range out {
		if _, dup := seen[p]; dup { // an unmerged path is listed once per stage
			continue
		}
		seen[p] = struct{}{}
		files = append(files, p)
	}
	return files, nil
}

// TreeEntry is one blob of a commit's tree.
type TreeEntry struct {
	Mode string // "100644", "100755" or "120000" (a symbolic link)
	OID  string // git's blob id: 40 hex characters, or 64 in a SHA-256 repository
}

// TreeOIDs maps every file of HEAD's tree to its mode and blob id
// (`ls-tree -r -z --full-tree HEAD`). Submodules are left out. Before the
// first commit the map is empty; an error means git failed.
func TreeOIDs(ctx context.Context, dir string) (map[string]TreeEntry, error) {
	out, err := runZ(ctx, dir, "ls-tree", "-r", "-z", "--full-tree", "HEAD")
	if err != nil {
		if Root(ctx, dir) != "" && Head(ctx, dir) == "" {
			return map[string]TreeEntry{}, nil
		}
		return nil, err
	}
	tree := make(map[string]TreeEntry, len(out))
	for _, line := range out {
		meta, path, ok := strings.Cut(line, "\t")
		parts := strings.Fields(meta)
		if !ok || len(parts) != 3 || path == "" {
			return nil, fmt.Errorf("git ls-tree: malformed entry %q", line)
		}
		if parts[1] != "blob" {
			continue
		}
		tree[path] = TreeEntry{Mode: parts[0], OID: parts[2]}
	}
	return tree, nil
}

// Upstream returns the commit the current branch's upstream points at and
// how many commits HEAD is ahead of it. ok is false, with "" and 0, when
// the branch has no upstream, HEAD is detached, or git fails.
func Upstream(ctx context.Context, dir string) (commit string, ahead int, ok bool) {
	commit = run(ctx, dir, "rev-parse", "--verify", "--quiet", "@{upstream}^{commit}")
	if commit == "" {
		return "", 0, false
	}
	count := run(ctx, dir, "rev-list", "--count", commit+"..HEAD")
	n, err := strconv.Atoi(count)
	if err != nil || n < 0 {
		return "", 0, false
	}
	return commit, n, true
}

// UnpushedPaths returns the paths that differ between upstream and HEAD
// (`diff --name-only -z --no-renames <upstream> HEAD`): both sides of a
// rename, added, changed and deleted files. upstream "" means
// "@{upstream}", which fails when the branch has none.
func UnpushedPaths(ctx context.Context, dir, upstream string) ([]string, error) {
	if upstream == "" {
		upstream = "@{upstream}"
	}
	if strings.HasPrefix(upstream, "-") {
		return nil, fmt.Errorf("git diff: invalid revision %q", upstream)
	}
	return runZ(ctx, dir, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff",
		"--no-relative", upstream, "HEAD", "--")
}

// DefaultBranch returns the branch origin/HEAD points at, else "main" or
// "master" when that local branch exists, else "".
func DefaultBranch(ctx context.Context, dir string) string {
	return DefaultBranchWith(ctx, func(ctx context.Context, args ...string) (string, error) {
		out, err := output(ctx, dir, args...)
		return strings.TrimSpace(string(out)), err
	})
}

// DefaultBranchWith is DefaultBranch over a caller's git runner: git runs
// one git command (args without "git" and "-C") in the repository and
// returns its stdout. It lets a caller with its own runner and timeout
// share the one implementation.
func DefaultBranchWith(ctx context.Context, git func(ctx context.Context, args ...string) (string, error)) string {
	if out, err := git(ctx, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if name := strings.TrimPrefix(strings.TrimSpace(out), "origin/"); name != "" {
			return name
		}
	}
	for _, name := range []string{"main", "master"} {
		if _, err := git(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+name); err == nil {
			return name
		}
	}
	return ""
}

func run(ctx context.Context, dir string, args ...string) string {
	out, err := output(ctx, dir, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// runZ runs a git command printing NUL-terminated fields and returns them
// untrimmed; an empty output is an empty slice.
func runZ(ctx context.Context, dir string, args ...string) ([]string, error) {
	out, err := output(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	return splitZ(args[0], out)
}

// splitZ splits the NUL-terminated output of a git command.
func splitZ(command string, out []byte) ([]string, error) {
	if len(out) == 0 {
		return []string{}, nil
	}
	if out[len(out)-1] != 0 {
		return nil, errors.New("git " + command + ": output not NUL-terminated")
	}
	fields := bytes.Split(out[:len(out)-1], []byte{0})
	list := make([]string, len(fields))
	for i, f := range fields {
		list[i] = string(f)
	}
	return list, nil
}

// FolderEnv is the environment without the variables that point git at a
// repository, or a config file, other than those of the folder it runs in.
// The others stay, GIT_CONFIG_GLOBAL and GIT_CONFIG_COUNT among them: they
// add configuration and name no repository.
func FolderEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_CONFIG":
			return true
		}
		return false
	})
}

func output(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return outputWith(ctx, dir, FolderEnv(), args...)
}

// outputWith is output with the environment env.
func outputWith(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("git %s: %w", args[0], ctxErr)
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("git %s: %w: %s", args[0], err, msg)
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}
