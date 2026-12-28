// Package gitprobe answers questions about the git repository of a working
// directory: cleanliness, commits since the latest tag, the default branch,
// a bounded log, a diff stat and a status summary, plus an escape hatch that
// runs an arbitrary read-only git command through an allowlist.
//
// The text probes return exactly one plain-text answer and never an error:
// failures map to the sentinels of package collect or to "". The typed
// probes (Commits, CommitsBetween, MergeBase, NumStat, DiffRanges, Changed,
// DiffStatAgainst, HeadMovesSince, TopLevel) return their failures as errors.
package gitprobe

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/codeparse"
	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
	"github.com/robbiebyrd/clued/mind-palace/timescale"
)

// DefaultTimeout bounds one git call when the Probe has no Runner.
const DefaultTimeout = 2 * time.Second * timescale.Factor

// Probe runs git against one repository.
type Probe struct {
	Root string // repository directory; "" means the working directory
	// Runner runs git; nil means collect.ExecRunner with DefaultTimeout and
	// gitinfo.FolderEnv, so the repository is Root's whatever GIT_DIR names.
	Runner collect.Runner
}

func (p Probe) root() string {
	if p.Root == "" {
		return "."
	}
	return p.Root
}

func (p Probe) runner() collect.Runner {
	if p.Runner == nil {
		return collect.ExecRunner{Timeout: DefaultTimeout, Env: gitinfo.FolderEnv()}
	}
	return p.Runner
}

// run executes `git -C <root> args...` through the Runner.
func (p Probe) run(ctx context.Context, args ...string) (string, error) {
	return p.runner().Run(ctx, "", "git", append([]string{"-C", p.root()}, args...)...)
}

// Git runs an arbitrary read-only git command and keeps the first limit
// lines of its output (limit <= 0 keeps everything). A command Allowed
// rejects is answered with collect.Fallback without running anything; a
// failing command answers with its partial output, or collect.NotGitRepo
// when it produced none.
func (p Probe) Git(ctx context.Context, args []string, limit int) string {
	if !Allowed(args) {
		return collect.Fallback("git", args)
	}
	out, err := p.run(ctx, args...)
	if err != nil && out == "" {
		return collect.NotGitRepo
	}
	return collect.Truncate(out, limit)
}

// IsClean is collect.Yes when `git status --porcelain` prints nothing, and
// collect.No otherwise or when git fails.
func (p Probe) IsClean(ctx context.Context) string {
	out, err := p.run(ctx, "status", "--porcelain")
	if err != nil || out != "" {
		return collect.No
	}
	return collect.Yes
}

// CommitsSinceTag counts the commits after the latest tag reachable from
// HEAD, or collect.Unknown when there is no tag or git fails.
func (p Probe) CommitsSinceTag(ctx context.Context) string {
	tag, err := p.run(ctx, "describe", "--tags", "--abbrev=0")
	if err != nil || tag == "" {
		return collect.Unknown
	}
	// The tag is passed after --end-of-options: a tag named like an option
	// is never read as one.
	count, err := p.run(ctx, "rev-list", "--count", "--end-of-options", tag+"..HEAD")
	if err != nil {
		return collect.Unknown
	}
	n, err := strconv.Atoi(strings.TrimSpace(count))
	if err != nil {
		return collect.Unknown
	}
	return strconv.Itoa(n)
}

// Origin is the URL of the "origin" remote, or "" when there is none.
func (p Probe) Origin(ctx context.Context) string {
	return gitinfo.Origin(ctx, p.root())
}

// Branch is the checked-out branch, or "" on a detached HEAD or outside a
// repository.
func (p Probe) Branch(ctx context.Context) string {
	return gitinfo.Branch(ctx, p.root())
}

// DefaultBranch is the branch origin/HEAD points at, else "main" or "master"
// when that local branch exists, else "" (gitinfo.DefaultBranchWith over
// the Probe's Runner).
func (p Probe) DefaultBranch(ctx context.Context) string {
	return gitinfo.DefaultBranchWith(ctx, p.run)
}

// OriginURL is the URL of the "origin" remote (`remote get-url origin`,
// with url.*.insteadOf applied, gitinfo.WithoutLogin), and "" with no error when there is no such
// remote. Every other failure, a timeout included, is an error: it says
// nothing about the remote.
//
// get-url exits 2 for a missing remote only since git 2.30; older git
// exits 128 as it does for any fatal error, and git before 2.7 has no
// get-url and exits 129 with its usage. So when get-url fails otherwise,
// the remote names `git remote` lists decide: origin is missing when it is
// not among them. When it is there and git has no get-url, `ls-remote
// --get-url` reads its URL with the same rewriting.
func (p Probe) OriginURL(ctx context.Context) (string, error) {
	out, err := p.run(ctx, "remote", "get-url", "origin")
	switch {
	case err == nil:
		return gitinfo.WithoutLogin(strings.TrimSpace(out)), nil
	case exitedWith(err, 2): // "No such remote"
		return "", nil
	case !exited(err): // a timeout, or git did not run
		return "", p.typedErr(ctx, err)
	}
	names, listErr := p.run(ctx, "remote")
	if listErr != nil {
		return "", p.typedErr(ctx, listErr)
	}
	if !containsAny(strings.Fields(names), "origin") {
		return "", nil
	}
	if !exitedWith(err, 129) {
		return "", p.typedErr(ctx, err)
	}
	out, err = p.run(ctx, "ls-remote", "--get-url", "origin")
	if err != nil {
		return "", p.typedErr(ctx, err)
	}
	return gitinfo.WithoutLogin(strings.TrimSpace(out)), nil
}

// CurrentBranch is the checked-out branch (`symbolic-ref --quiet HEAD`
// without refs/heads/), and "" with no error on a detached HEAD. Every
// other failure is an error. The full ref is read because --short
// qualifies a name a tag shares ("heads/<branch>").
func (p Probe) CurrentBranch(ctx context.Context) (string, error) {
	out, err := p.run(ctx, "symbolic-ref", "--quiet", "HEAD")
	switch {
	case err == nil:
		ref := strings.TrimSpace(out)
		name, ok := strings.CutPrefix(ref, "refs/heads/")
		if !ok || name == "" {
			return "", fmt.Errorf("git symbolic-ref HEAD: %q is not a branch", ref)
		}
		return name, nil
	case exitedWith(err, 1): // HEAD is no symbolic ref: detached
		return "", nil
	}
	return "", p.typedErr(ctx, err)
}

// DefaultBranchName resolves the default branch as DefaultBranch does (the
// branch origin/HEAD points at, else a local main or master), and is ""
// with no error when there is none. A failure to read any of those refs is
// an error, not "no default branch". origin/HEAD is read as a full ref for
// the reason CurrentBranch gives.
func (p Probe) DefaultBranchName(ctx context.Context) (string, error) {
	out, err := p.run(ctx, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	switch {
	case err == nil:
		if name, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/remotes/origin/"); ok && name != "" {
			return name, nil
		}
	case exitedWith(err, 1): // no origin/HEAD, or not a symbolic ref
	default:
		return "", p.typedErr(ctx, err)
	}
	for _, name := range []string{"main", "master"} {
		ok, err := p.HasBranch(ctx, name)
		if err != nil {
			return "", err
		}
		if ok {
			return name, nil
		}
	}
	return "", nil
}

// exitedWith reports whether git ran and exited with code, as opposed to
// running out of time or failing to start.
func exitedWith(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && !isContextErr(err) && exit.ExitCode() == code
}

// exited reports whether git ran and exited non-zero, as opposed to running
// out of time or failing to start.
func exited(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && !isContextErr(err)
}

// Log is `git log --oneline -n <n> <ref>`, or "" when git fails. ref is
// passed after --end-of-options, so it is never read as an option.
func (p Probe) Log(ctx context.Context, ref string, n int) string {
	out, err := p.run(ctx, "log", "--oneline", "-n", strconv.Itoa(n), "--end-of-options", ref, "--")
	if err != nil {
		return ""
	}
	return out
}

// DiffStat is `git diff --stat <base>...HEAD`, or "" when git fails or
// there is no difference. base is passed after --end-of-options, so it is
// never read as an option.
func (p Probe) DiffStat(ctx context.Context, base string) string {
	out, err := p.run(ctx, "diff", "--stat", "--end-of-options", base+"...HEAD")
	if err != nil {
		return ""
	}
	return out
}

// StatusSummary is collect.Clean when nothing is changed, "1 changed file" or "<N> changed files"
// counting the lines of `git status --porcelain` otherwise, or "" when git
// fails.
func (p Probe) StatusSummary(ctx context.Context) string {
	out, err := p.run(ctx, "status", "--porcelain")
	if err != nil {
		return ""
	}
	if out == "" {
		return collect.Clean
	}
	n := strings.Count(out, "\n") + 1
	if n == 1 {
		return "1 changed file"
	}
	return strconv.Itoa(n) + " changed files"
}

// ErrNotRepo is returned by the typed probes when the directory is not in a
// git repository. A deadline, a cancellation or any other failure is a
// different error: "not here" and "failed this time" are not the same.
var ErrNotRepo = errors.New("not a git repository")

// isContextErr reports a deadline or cancellation, which no probe may read
// as an answer about the repository.
func isContextErr(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// typedErr classifies a failed git call without reading git's (localized)
// text: a context error passes through unchanged; otherwise `rev-parse
// --git-dir` decides, and only git exiting non-zero there means the
// directory is no repository. Everything else keeps its own error.
func (p Probe) typedErr(ctx context.Context, err error) error {
	if isContextErr(err) {
		return err
	}
	_, rpErr := p.run(ctx, "rev-parse", "--git-dir")
	var exit *exec.ExitError
	if rpErr != nil && !isContextErr(rpErr) && errors.As(rpErr, &exit) {
		return fmt.Errorf("%w: %v", ErrNotRepo, err)
	}
	return err
}

// Commits is the newest n commits reachable from ref, newest first. A
// repository with no commits yet is a repository: it has none, so the answer
// is an empty list and no error; there an unknown ref other than HEAD or the
// unborn branch is also answered with the empty list.
// ref is passed after --end-of-options, so it is never read as an option.
func (p Probe) Commits(ctx context.Context, ref string, n int) ([]ctxdata.Commit, error) {
	out, err := p.run(ctx, "log", commitFormat, "-n", strconv.Itoa(n), "--end-of-options", ref, "--")
	if err != nil {
		err = p.typedErr(ctx, err)
		if isContextErr(err) || errors.Is(err, ErrNotRepo) {
			return nil, err
		}
		// `rev-parse --verify --quiet HEAD` exits 1, silently, when HEAD names
		// no commit; any other failure is a real one.
		_, headErr := p.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
		var exit *exec.ExitError
		if errors.As(headErr, &exit) && !isContextErr(headErr) && exit.ExitCode() == 1 {
			return []ctxdata.Commit{}, nil
		}
		return nil, err
	}
	return parseCommits(out)
}

// commitFormat is the log format parseCommits reads: abbreviated sha,
// subject, author and author time, separated by US (0x1f), which no
// subject or name contains.
const commitFormat = "--format=%h%x1f%s%x1f%an%x1f%aI"

// parseCommits reads the lines of a log printed with commitFormat.
func parseCommits(out string) ([]ctxdata.Commit, error) {
	commits := []ctxdata.Commit{}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\x1f")
		if len(f) != 4 {
			return nil, fmt.Errorf("git log: unexpected line %q", line)
		}
		t, err := time.Parse(time.RFC3339, f[3])
		if err != nil {
			return nil, fmt.Errorf("git log: %w", err)
		}
		commits = append(commits, ctxdata.Commit{SHA: f[0], Subject: f[1], Author: f[2], Time: t})
	}
	return commits, nil
}

// MergeBase is the best common ancestor of a and b: its sha, abbreviated
// as Commit.SHA is, and its commit time. Histories with no common ancestor
// are "" and the zero time with no error; an unknown ref, like any other
// failure, is an error. Both refs are passed after --end-of-options, so
// neither is read as an option.
func (p Probe) MergeBase(ctx context.Context, a, b string) (string, time.Time, error) {
	full, err := p.run(ctx, "merge-base", "--end-of-options", a, b)
	if err != nil {
		// merge-base exits 1, printing nothing, when there is no common
		// ancestor; an unknown ref is fatal (128).
		if exitedWith(err, 1) && full == "" {
			return "", time.Time{}, nil
		}
		return "", time.Time{}, p.typedErr(ctx, err)
	}
	full = strings.TrimSpace(full)
	out, err := p.run(ctx, "log", "-1", "--format=%h%x1f%cI", "--end-of-options", full, "--")
	if err != nil {
		return "", time.Time{}, p.typedErr(ctx, err)
	}
	sha, at, ok := strings.Cut(strings.TrimSpace(out), "\x1f")
	if !ok || sha == "" {
		return "", time.Time{}, fmt.Errorf("git log: unexpected merge base %q", out)
	}
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("git log: %w", err)
	}
	return sha, t, nil
}

// CommitsBetween is the commits of HEAD that base does not reach
// (base..HEAD), newest first, at most n of them; more reports that there
// are others past the n. HEAD at base is an empty list. base is passed
// after --end-of-options, so it is never read as an option.
func (p Probe) CommitsBetween(ctx context.Context, base string, n int) ([]ctxdata.Commit, bool, error) {
	out, err := p.run(ctx, "log", commitFormat, "-n", strconv.Itoa(n+1), "--end-of-options", base+"..HEAD", "--")
	if err != nil {
		return nil, false, p.typedErr(ctx, err)
	}
	commits, err := parseCommits(out)
	if err != nil {
		return nil, false, err
	}
	if len(commits) > n {
		return commits[:n], true, nil
	}
	return commits, false, nil
}

// NumStat is the files HEAD changed since its merge base with base
// (`diff --numstat -z -M base...HEAD`), in git's order, with the lines
// each added and removed. A rename is its new Path with its OldPath; a
// binary file is Binary with zero counts. With -z git prints paths as they
// are, unquoted, so spaces, tabs and non-ASCII names come through intact.
// base is passed after --end-of-options, so it is never read as an option.
func (p Probe) NumStat(ctx context.Context, base string) ([]ctxdata.FileChange, error) {
	out, err := p.run(ctx, "diff", "--numstat", "-z", "-M", "--end-of-options", base+"...HEAD", "--")
	if err != nil {
		return nil, p.typedErr(ctx, err)
	}
	return parseNumStat(out)
}

// parseNumStat reads `diff --numstat -z` records: "added\tremoved\tpath\0",
// or for a rename "added\tremoved\t\0old\0new\0"; binary files count "-".
func parseNumStat(out string) ([]ctxdata.FileChange, error) {
	files := []ctxdata.FileChange{}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		rec := fields[i]
		if rec == "" {
			continue // the terminator after the last record
		}
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			return nil, fmt.Errorf("git diff --numstat: unexpected record %q", rec)
		}
		fc := ctxdata.FileChange{Path: f[2]}
		if f[0] == "-" && f[1] == "-" {
			fc.Binary = true
		} else {
			var errA, errR error
			fc.Added, errA = strconv.Atoi(f[0])
			fc.Removed, errR = strconv.Atoi(f[1])
			if errA != nil || errR != nil {
				return nil, fmt.Errorf("git diff --numstat: unexpected counts in %q", rec)
			}
		}
		if fc.Path == "" {
			// A rename: the old and the new path follow as fields of their own.
			if i+2 >= len(fields) || fields[i+1] == "" || fields[i+2] == "" {
				return nil, fmt.Errorf("git diff --numstat: incomplete rename record %q", rec)
			}
			fc.OldPath, fc.Path = fields[i+1], fields[i+2]
			i += 2
		}
		files = append(files, fc)
	}
	return files, nil
}

// Changed lists the paths `git status` reports as changed, one entry each: a
// rename is its new path. It never takes the index lock, so it does not
// rewrite the index.
func (p Probe) Changed(ctx context.Context) ([]string, error) {
	out, err := p.run(ctx, "--no-optional-locks", "status", "--porcelain", "-z")
	if err != nil {
		return nil, p.typedErr(ctx, err)
	}
	paths := []string{}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		paths = append(paths, f[3:])
		if f[0] == 'R' || f[0] == 'C' || f[1] == 'R' || f[1] == 'C' {
			i++ // the original path follows as its own field
		}
	}
	return paths, nil
}

// HeadMove is one entry of HEAD's reflog: when HEAD moved and the action
// that moved it, as the reflog names it ("commit", "commit (amend)",
// "checkout", "pull", "reset", "rebase (finish)", "merge origin/main").
type HeadMove struct {
	At     time.Time
	Action string
}

// headMovesArgs reads the newest 50 entries of HEAD's reflog, each as its
// selector with the time in seconds (HEAD@{<unix>}) and its subject,
// separated by US (0x1f).
var headMovesArgs = []string{"reflog", "show", "--date=unix", "--format=%gd%x1f%gs", "-n", "50", "HEAD", "--"}

// HeadMovesSince is the moves of HEAD after t, newest first, from the newest
// 50 entries of its reflog. A repository with no commit yet has no reflog,
// so it has no moves and no error; a repository whose HEAD keeps no reflog
// answers the same. The reflog is per worktree: a linked worktree reads its
// own HEAD's.
func (p Probe) HeadMovesSince(ctx context.Context, t time.Time) ([]HeadMove, error) {
	out, err := p.run(ctx, headMovesArgs...)
	if err != nil {
		err = p.typedErr(ctx, err)
		if isContextErr(err) || errors.Is(err, ErrNotRepo) {
			return nil, err
		}
		// `rev-parse --verify --quiet HEAD` exits 1, silently, when HEAD
		// names no commit: an unborn branch, whose reflog does not exist.
		_, headErr := p.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
		if exitedWith(headErr, 1) {
			return []HeadMove{}, nil
		}
		return nil, err
	}
	return parseHeadMoves(out, t)
}

// parseHeadMoves reads the reflog lines headMovesArgs prints and keeps the
// moves after t. The action is the subject before its first ':' (the whole
// subject when it has none).
func parseHeadMoves(out string, t time.Time) ([]HeadMove, error) {
	moves := []HeadMove{}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		sel, subject, ok := strings.Cut(line, "\x1f")
		secs, isTime := strings.CutPrefix(sel, "HEAD@{")
		secs, closed := strings.CutSuffix(secs, "}")
		n, err := strconv.ParseInt(secs, 10, 64)
		if !ok || !isTime || !closed || err != nil {
			return nil, fmt.Errorf("git reflog: unexpected line %q", line)
		}
		at := time.Unix(n, 0)
		if !at.After(t) {
			continue
		}
		action, _, _ := strings.Cut(subject, ":")
		moves = append(moves, HeadMove{At: at, Action: strings.TrimSpace(action)})
	}
	return moves, nil
}

// TopLevel is the absolute path of the working tree's top level (`rev-parse
// --show-toplevel`), in the operating system's form. Outside a repository
// the error is ErrNotRepo.
func (p Probe) TopLevel(ctx context.Context) (string, error) {
	out, err := p.run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", p.typedErr(ctx, err)
	}
	top := strings.TrimSpace(out)
	if top == "" {
		return "", fmt.Errorf("git rev-parse --show-toplevel: no top level (a bare repository?)")
	}
	return filepath.FromSlash(top), nil
}

// DiffStatAgainst is `git diff <base>...HEAD --stat`; unlike DiffStat a
// failure is an error, and an empty difference is "" with no error.
func (p Probe) DiffStatAgainst(ctx context.Context, base string) (string, error) {
	out, err := p.run(ctx, "diff", "--stat", "--end-of-options", base+"...HEAD")
	if err != nil {
		return "", p.typedErr(ctx, err)
	}
	return out, nil
}

// HasBranch reports whether the local branch name exists. A repository
// without it is false and no error; any other failure is an error.
func (p Probe) HasBranch(ctx context.Context, name string) (bool, error) {
	return p.HasRef(ctx, "refs/heads/"+name)
}

// HasRef reports whether the full ref name (refs/remotes/origin/main)
// exists. A repository without it is false and no error; any other
// failure is an error.
func (p Probe) HasRef(ctx context.Context, ref string) (bool, error) {
	_, err := p.run(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", ref)
	if err == nil {
		return true, nil
	}
	err = p.typedErr(ctx, err)
	var exit *exec.ExitError
	if errors.As(err, &exit) && !isContextErr(err) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

// Allowed reports whether args is a read-only git command: the first
// argument must be an allowed subcommand and no argument may write a ref,
// a file or redirect git to another repository.
func Allowed(args []string) bool {
	if len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return false
	}
	for _, a := range args {
		if a == "-o" || strings.HasPrefix(a, "--output") {
			return false
		}
		for _, p := range []string{"--exec-path", "--git-dir", "--work-tree", "-C", "-c"} {
			if strings.HasPrefix(a, p) {
				return false
			}
		}
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "log", "status", "diff", "show", "rev-parse", "describe", "ls-files",
		"blame", "shortlog", "rev-list", "ls-tree", "cat-file", "name-rev",
		"for-each-ref", "grep":
		return true
	case "reflog":
		return !containsAny(rest, "expire", "delete")
	case "branch":
		return branchAllowed(rest)
	case "tag":
		return tagAllowed(rest)
	case "remote":
		return remoteAllowed(rest)
	case "stash":
		return len(rest) > 0 && (rest[0] == "list" || rest[0] == "show")
	case "config":
		return len(rest) > 0 && containsAny([]string{rest[0]},
			"--get", "--get-all", "--get-regexp", "--list", "-l")
	case "symbolic-ref":
		return symbolicRefAllowed(rest)
	case "merge-base":
		// --fork-point reads the reflog of a ref to guess where a branch
		// forked; nothing here needs it.
		return !containsAny(rest, "--fork-point")
	}
	return false
}

func containsAny(args []string, words ...string) bool {
	for _, a := range args {
		for _, w := range words {
			if a == w {
				return true
			}
		}
	}
	return false
}

func branchAllowed(rest []string) bool {
	for _, a := range rest {
		if strings.HasPrefix(a, "--set-upstream-to=") {
			return false
		}
	}
	return !containsAny(rest,
		"-d", "-D", "-m", "-M", "-c", "-C", "-u", "-f",
		"--delete", "--move", "--copy", "--force", "--set-upstream-to",
		"--unset-upstream", "--edit-description", "--track", "--no-track",
		"--create-reflog")
}

var tagListFlags = []string{
	"-l", "--list", "-n", "--sort", "--contains", "--no-contains",
	"--points-at", "--merged", "--no-merged", "--format", "--column",
	"--no-column", "-i", "--ignore-case",
}

func tagAllowed(rest []string) bool {
	for _, a := range rest {
		if !strings.HasPrefix(a, "-") || !tagFlagAllowed(a) {
			return false
		}
	}
	return true
}

func tagFlagAllowed(a string) bool {
	for _, f := range tagListFlags {
		if a == f {
			return true
		}
		if strings.HasPrefix(a, f+"=") && f != "-l" && f != "-n" && f != "-i" {
			return true
		}
		if f == "-n" && strings.HasPrefix(a, "-n") && isDigits(a[2:]) {
			return true
		}
	}
	return false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func remoteAllowed(rest []string) bool {
	if len(rest) == 0 {
		return true
	}
	switch rest[0] {
	case "-v", "--verbose":
		return len(rest) == 1
	case "show", "get-url":
		return true
	}
	return false
}

// symbolicRefAllowed admits reading one ref: a second non-flag argument
// would set it, and -d/--delete would remove it.
func symbolicRefAllowed(rest []string) bool {
	refs := 0
	for _, a := range rest {
		if a == "-d" || a == "--delete" {
			return false
		}
		if !strings.HasPrefix(a, "-") {
			refs++
		}
	}
	return refs <= 1
}

// Limits of DiffRanges, the graph/impact route's (server/codeapi
// MaxImpactFiles and MaxImpactRanges).
const (
	// MaxDiffFiles bounds the files DiffRanges returns.
	MaxDiffFiles = 100
	// MaxDiffRanges bounds the ranges of one file: past it the ranges
	// closest to each other are merged.
	MaxDiffRanges = 50
	// MaxRemovedLines bounds the removed lines kept per file (the text
	// ctxdata.FileRanges.Removed matches names on); past it RemovedCut is
	// set.
	MaxRemovedLines = 500
	// MaxRemovedLineBytes bounds a kept removed line; a longer one is cut
	// there and RemovedCut is set.
	MaxRemovedLineBytes = 1024
)

// DiffRanges is the files the working tree changed against base (a commit,
// the merge base), tracked uncommitted edits included, with the changed
// line ranges of each (`diff -U0 -M <base>`): code files (a codeparse
// language) and documents (Markdown) only, in git's order, at most
// MaxDiffFiles of them; more reports that others were left out. A rename
// is its new path with its OldPath; a deleted file is Deleted with no
// Ranges; a binary file is skipped. The removed lines' text is kept, at
// most MaxRemovedLines per file of MaxRemovedLineBytes each. Untracked files are not in the diff.
// paths, when given, limit the diff to those files and directories
// (relative to the repository root, read literally: no glob or other
// pathspec magic) before the cap; a file renamed from outside them is an
// added file.
// base is passed after --end-of-options, so it is never read as an option.
func (p Probe) DiffRanges(ctx context.Context, base string, paths ...string) (files []ctxdata.FileRanges, more bool, err error) {
	// The prefixes, the relative paths, the hunk context and the textconv
	// drivers are pinned so no git configuration changes what is parsed.
	args := []string{"--literal-pathspecs", "diff", "-U0", "--inter-hunk-context=0", "--no-color", "--no-ext-diff", "--no-textconv",
		"--no-relative", "--src-prefix=a/", "--dst-prefix=b/", "-M", "--end-of-options", base, "--"}
	out, err := p.run(ctx, append(args, paths...)...)
	if err != nil {
		return nil, false, p.typedErr(ctx, err)
	}
	all, err := parseDiffRanges(out)
	if err != nil {
		return nil, false, err
	}
	files = []ctxdata.FileRanges{}
	for _, f := range all {
		if f.binary || f.Path == "" || codeparse.Detect(f.Path, nil, nil).Lang == "" {
			continue
		}
		if len(files) == MaxDiffFiles {
			return files, true, nil
		}
		f.Ranges = capRanges(f.Ranges, MaxDiffRanges)
		f.OldRanges = capRanges(f.OldRanges, MaxDiffRanges)
		files = append(files, f.FileRanges)
	}
	return files, false, nil
}

// diffFile is one file of a patch as parseDiffRanges reads it.
type diffFile struct {
	ctxdata.FileRanges
	binary bool
	// header is the path the diff --git line names (both sides equal),
	// minus the path of --- and plus that of +++.
	header, minus, plus string
	renamed             bool
}

// hunkHeader reads "@@ -a[,b] +c[,d] @@".
var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// parseDiffRanges reads a patch printed by DiffRanges' diff: one file per
// "diff --git" line, its paths from the ---, +++ and rename lines (C-quoted
// by git when they hold special characters) and its ranges from the hunk
// headers. Each hunk's lines are skipped by its counts, so no content line
// is read as a header; the removed ones are kept (keepRemoved).
func parseDiffRanges(out string) ([]diffFile, error) {
	var files []diffFile
	var cur *diffFile
	flush := func() {
		if cur == nil {
			return
		}
		f := *cur
		switch {
		case f.renamed:
			// Path and OldPath come from the rename lines.
		case f.Deleted:
			f.Path = cmp.Or(f.minus, f.header)
		default:
			f.Path = cmp.Or(f.plus, f.header)
		}
		files = append(files, f)
		cur = nil
	}
	oldLeft, newLeft := 0, 0
	for line := range strings.SplitSeq(out, "\n") {
		if oldLeft > 0 || newLeft > 0 {
			switch {
			case strings.HasPrefix(line, "-"):
				oldLeft--
				if cur != nil {
					keepRemoved(&cur.FileRanges, line[1:])
				}
				continue
			case strings.HasPrefix(line, "+"):
				newLeft--
				continue
			case strings.HasPrefix(line, " "):
				oldLeft--
				newLeft--
				continue
			case strings.HasPrefix(line, `\`):
				continue
			}
			// A hunk shorter than its header said: read on as headers.
			oldLeft, newLeft = 0, 0
		}
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			cur = &diffFile{header: headerPath(strings.TrimPrefix(line, "diff --git "))}
		case cur == nil:
			// "* Unmerged path …" and anything else outside a file.
		case strings.HasPrefix(line, "@@ "):
			m := hunkHeader.FindStringSubmatch(line)
			if m == nil {
				return nil, fmt.Errorf("git diff: unexpected hunk header %q", line)
			}
			a, b, c, d := atoiOr(m[1], 0), atoiOr(m[2], 1), atoiOr(m[3], 0), atoiOr(m[4], 1)
			if b > 0 {
				cur.OldRanges = append(cur.OldRanges, [2]int{a, a + b - 1})
			}
			if d > 0 {
				cur.Ranges = append(cur.Ranges, [2]int{c, c + d - 1})
			} else if !cur.Deleted {
				// Lines went after line c: the change is at c.
				at := max(c, 1)
				cur.Ranges = append(cur.Ranges, [2]int{at, at})
			}
			oldLeft, newLeft = b, d
		case strings.HasPrefix(line, "deleted file mode "):
			cur.Deleted = true
		case strings.HasPrefix(line, "rename from "):
			cur.OldPath, cur.renamed = unquotePath(strings.TrimPrefix(line, "rename from ")), true
		case strings.HasPrefix(line, "rename to "):
			cur.Path, cur.renamed = unquotePath(strings.TrimPrefix(line, "rename to ")), true
		case strings.HasPrefix(line, "--- "):
			if p := strings.TrimPrefix(line, "--- "); p != "/dev/null" {
				cur.minus = strings.TrimPrefix(unquotePath(p), "a/")
			}
		case strings.HasPrefix(line, "+++ "):
			if p := strings.TrimPrefix(line, "+++ "); p == "/dev/null" {
				cur.Deleted = true
			} else {
				cur.plus = strings.TrimPrefix(unquotePath(p), "b/")
			}
		case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
			cur.binary = true
		}
	}
	flush()
	// A deleted file's ranges are its old lines only.
	for i := range files {
		if files[i].Deleted {
			files[i].Ranges = nil
		}
	}
	return files, nil
}

// keepRemoved adds a removed line's text to f, within MaxRemovedLines and
// MaxRemovedLineBytes (a cut stays valid UTF-8), setting RemovedCut past
// either. The text is copied, so the diff's output is not kept alive.
func keepRemoved(f *ctxdata.FileRanges, text string) {
	if len(f.RemovedLines) == MaxRemovedLines {
		f.RemovedCut = true
		return
	}
	if len(text) > MaxRemovedLineBytes {
		text = strings.ToValidUTF8(text[:MaxRemovedLineBytes], "")
		f.RemovedCut = true
	}
	f.RemovedLines = append(f.RemovedLines, strings.Clone(text))
}

func atoiOr(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// unquotePath reads a path as git prints it in a patch: C-quoted when it
// holds special characters, else as it is, with the tab git appends to a
// name that holds a space.
func unquotePath(s string) string {
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s
	}
	return strings.TrimSuffix(s, "\t")
}

// headerPath is the path of a "diff --git a/X b/X" line when both sides
// name the same path (a mode change, an empty file added or deleted, which
// print no --- and +++ lines); "" otherwise.
func headerPath(s string) string {
	var a, b string
	if strings.HasPrefix(s, `"`) {
		q, err := strconv.QuotedPrefix(s)
		if err != nil {
			return ""
		}
		a, b = unquotePath(q), strings.TrimPrefix(s[len(q):], " ")
		b = unquotePath(b)
	} else {
		// Unquoted, the two sides have the same length when they name the
		// same path: "a/X b/X".
		if len(s)%2 == 0 {
			return ""
		}
		half := len(s) / 2
		a, b = s[:half], s[half+1:]
		if s[half] != ' ' {
			return ""
		}
	}
	x, okA := strings.CutPrefix(a, "a/")
	y, okB := strings.CutPrefix(b, "b/")
	if !okA || !okB || x != y {
		return ""
	}
	return x
}

// capRanges sorts ranges, merges those that overlap or touch, and, while
// more than limit remain, merges the two closest to each other.
func capRanges(rs [][2]int, limit int) [][2]int {
	if len(rs) == 0 {
		return nil
	}
	rs = slices.Clone(rs)
	slices.SortFunc(rs, func(a, b [2]int) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	merged := rs[:1]
	for _, r := range rs[1:] {
		last := &merged[len(merged)-1]
		if r[0] <= last[1]+1 {
			last[1] = max(last[1], r[1])
			continue
		}
		merged = append(merged, r)
	}
	if len(merged) <= limit {
		return merged
	}
	// Close the smallest gaps: the n-limit of them, smallest first, ties
	// to the earlier gap.
	gaps := make([]int, len(merged)-1)
	for i := range gaps {
		gaps[i] = i
	}
	slices.SortStableFunc(gaps, func(i, j int) int {
		return cmp.Compare(merged[i+1][0]-merged[i][1], merged[j+1][0]-merged[j][1])
	})
	closed := make([]bool, len(merged)-1)
	for _, g := range gaps[:len(merged)-limit] {
		closed[g] = true
	}
	out := [][2]int{merged[0]}
	for i, r := range merged[1:] {
		if closed[i] {
			out[len(out)-1][1] = r[1]
			continue
		}
		out = append(out, r)
	}
	return out
}
