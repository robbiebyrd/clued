// Package repovis learns who can read the repository a folder is in from
// the visibility of its git remotes, for the sessionIds setting of plans and
// stories (service.WithSession).
//
// Only repositories on github.com can be asked about, through gh. Each
// answer, "unknown" included, is kept in a small file outside the
// repository, so a write asks at most once per remote and age, and never
// waits longer than the Checker's timeout. No error leaves the package:
// whatever goes wrong is service.VisibilityUnknown.
package repovis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ghprobe"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
)

// DefaultTimeout bounds everything one Of call may wait for.
const DefaultTimeout = 2 * time.Second

// How long an answer is used before the remote is asked about again. A
// private repository can be made public, so that answer is renewed daily; a
// public one that became private only misses ids for a while; an unknown one
// is asked again soon, for a login or a network that came back.
const (
	privateAge = 24 * time.Hour
	publicAge  = 7 * 24 * time.Hour
	unknownAge = 15 * time.Minute
)

// Checker answers for folders.
type Checker struct {
	// CacheDir is the folder of the kept answers, outside any repository.
	CacheDir string
	// Timeout bounds one Of call; zero means DefaultTimeout.
	Timeout time.Duration
	// Runner runs gh; nil means collect.ExecRunner.
	Runner collect.Runner
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Of returns the visibility of the repositories the folders are in, which
// need not exist yet. Private takes every remote of all of them being known
// to be private; one public or unknown remote decides otherwise. Without any
// remote it is service.VisibilityLocal.
func (c Checker) Of(ctx context.Context, dirs ...string) service.Visibility {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var repos []string
	for _, dir := range dirs {
		urls, err := gitinfo.Remotes(ctx, existing(dir))
		if err != nil {
			return service.VisibilityUnknown
		}
		for _, u := range urls {
			repo, ok := githubRepo(u)
			if !ok {
				return service.VisibilityUnknown
			}
			if !slices.Contains(repos, repo) {
				repos = append(repos, repo)
			}
		}
	}
	if len(repos) == 0 {
		return service.VisibilityLocal
	}

	// A kept answer that decides spares the others a question.
	var ask []string
	for _, repo := range repos {
		switch v, ok := c.load(repo); {
		case !ok:
			ask = append(ask, repo)
		case v != service.VisibilityPrivate:
			return v
		}
	}
	answers := make(chan service.Visibility, len(ask))
	for _, repo := range ask {
		go func() { answers <- c.ask(ctx, repo) }()
	}
	worst := service.VisibilityPrivate
	for range ask {
		if v := <-answers; v != service.VisibilityPrivate && worst != service.VisibilityPublic {
			worst = v
		}
	}
	return worst
}

// ask asks gh about one repository and keeps the answer.
func (c Checker) ask(ctx context.Context, repo string) service.Visibility {
	runner := c.Runner
	if runner == nil {
		// ctx has the time limit; a child of gh does not outlast it either.
		runner = collect.ExecRunner{WaitDelay: 100 * time.Millisecond}
	}
	v := service.VisibilityUnknown
	// The error can quote gh's output: it is dropped, never shown.
	answer, err := ghprobe.Probe{Runner: runner}.RepoVisibility(ctx, repo)
	if err == nil {
		switch strings.ToUpper(answer) {
		case "PRIVATE":
			v = service.VisibilityPrivate
		case "PUBLIC", "INTERNAL": // internal: a whole enterprise reads it
			v = service.VisibilityPublic
		}
	}
	if ctx.Err() != context.Canceled { // a write given up says nothing about the remote
		c.keep(repo, v)
	}
	return v
}

// record is the content of one cache file.
type record struct {
	Visibility service.Visibility `json:"visibility"`
	CheckedAt  time.Time          `json:"checkedAt"`
}

func (c Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// path is the cache file of a repository: the hash of its URL without user
// info, scheme and ".git", so every clone of it shares the file and the
// folder names no repository.
func (c Checker) path(repo string) string {
	sum := sha256.Sum256([]byte("github.com/" + repo))
	return filepath.Join(c.CacheDir, hex.EncodeToString(sum[:])[:32]+".json")
}

// load returns the kept answer; ok is false when there is none, it cannot be
// read, or it is too old.
func (c Checker) load(repo string) (v service.Visibility, ok bool) {
	raw, err := os.ReadFile(c.path(repo))
	if err != nil {
		return "", false
	}
	var r record
	if json.Unmarshal(raw, &r) != nil {
		return "", false
	}
	var age time.Duration
	switch r.Visibility {
	case service.VisibilityPrivate:
		age = privateAge
	case service.VisibilityPublic:
		age = publicAge
	case service.VisibilityUnknown:
		age = unknownAge
	}
	since := c.now().Sub(r.CheckedAt)
	return r.Visibility, since >= 0 && since < age
}

// keep writes the answer (0600, folder 0700, replaced atomically). A failure
// only means the next write asks again.
func (c Checker) keep(repo string, v service.Visibility) {
	raw, err := json.Marshal(record{Visibility: v, CheckedAt: c.now().UTC()})
	if err != nil {
		return
	}
	if os.MkdirAll(c.CacheDir, 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(c.CacheDir, ".visibility-*.tmp") // 0600
	if err != nil {
		return
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), c.path(repo)) != nil {
		os.Remove(tmp.Name())
	}
}

// repoNameRe is the shape of an owner or repository name on GitHub.
var repoNameRe = regexp.MustCompile(`^[a-z0-9_.-]+$`)

// githubRepo is "owner/name", lower-cased, of a github.com remote in any of
// git's URL forms; ok is false for every other remote, an ssh host alias and
// GitHub Enterprise Server included.
func githubRepo(remote string) (repo string, ok bool) {
	host, path := projects.SplitOrigin(strings.TrimSpace(remote))
	host, _, _ = strings.Cut(strings.ToLower(host), ":")
	switch host {
	case "github.com", "www.github.com", "ssh.github.com": // the last is ssh over port 443
	default:
		return "", false
	}
	path = strings.TrimSuffix(strings.Trim(strings.ToLower(path), "/"), ".git")
	owner, name, _ := strings.Cut(path, "/")
	if !repoNameRe.MatchString(owner) || !repoNameRe.MatchString(name) {
		return "", false
	}
	return owner + "/" + name, true
}

// existing is dir or its nearest parent that exists: the first plan of a
// repository is written before docs/plans is there.
func existing(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir
		}
		dir = parent
	}
}
