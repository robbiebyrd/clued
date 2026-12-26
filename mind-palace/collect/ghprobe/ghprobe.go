// Package ghprobe answers questions about the GitHub side of a repository
// through the gh CLI: the open pull request of a branch, the visibility of a
// repository, and any read-only gh command a context collector wants to quote.
//
// Allowed is the gate: only nouns and verbs that read state pass, so a probe
// can never merge, create, delete, log in or open a browser. Everything that
// goes wrong (gh missing, not authenticated, offline, a disallowed command)
// maps to a sentinel from package collect; only BranchPR and RepoVisibility
// return an error.
package ghprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
)

// DefaultTimeout bounds one gh call when the Probe has no Runner: gh talks to
// the network, so it gets more room than collect.DefaultTimeout.
const DefaultTimeout = 15 * time.Second

// Probe runs gh in a repository.
type Probe struct {
	Root string // repository directory; "" means the working directory
	// Runner runs gh; nil means collect.ExecRunner with DefaultTimeout and
	// gitinfo.FolderEnv, so the repository is Root's whatever GIT_DIR names.
	// GH_REPO still chooses another one.
	Runner collect.Runner
}

func (p Probe) runner() collect.Runner {
	if p.Runner != nil {
		return p.Runner
	}
	return collect.ExecRunner{Timeout: DefaultTimeout, Env: gitinfo.FolderEnv()}
}

// readVerbs are the verbs that only read state, for the nouns in readNouns.
var readVerbs = map[string]bool{
	"list":   true,
	"view":   true,
	"status": true,
	"checks": true,
	"diff":   true,
	"ls":     true,
}

// readNouns are the nouns allowed with any verb of readVerbs. The value
// narrows the verbs further when non-nil.
var readNouns = map[string]map[string]bool{
	"pr":       nil,
	"issue":    nil,
	"run":      nil,
	"release":  nil,
	"repo":     nil,
	"workflow": nil,
	"label":    nil,
	"cache":    nil,
	"gist":     nil,
	"project":  nil,
	"ruleset":  nil,
	"variable": {"list": true},
	"secret":   {"list": true},
}

// Allowed reports whether gh args is a read-only command a probe may run.
//
// The first argument is the noun and must not be a flag. Resource nouns (pr,
// issue, run, ...) need a read verb (list, view, status, checks, diff, ls;
// secret and variable only list) and must not carry --web or -w. search is
// allowed with any verb, auth only as auth status, and api only without a
// method or body flag other than GET. Every other noun is refused.
func Allowed(args []string) bool {
	if len(args) == 0 {
		return false
	}
	noun := args[0]
	if noun == "" || strings.HasPrefix(noun, "-") {
		return false
	}
	rest := args[1:]
	switch noun {
	case "search":
		return len(rest) > 0
	case "auth":
		return len(rest) == 1 && rest[0] == "status"
	case "api":
		return apiAllowed(rest)
	}
	verbs, ok := readNouns[noun]
	if !ok {
		return false
	}
	if len(rest) == 0 {
		return false
	}
	verb := rest[0]
	if verbs == nil {
		verbs = readVerbs
	}
	if !verbs[verb] {
		return false
	}
	for _, a := range rest[1:] {
		if a == "--web" || a == "-w" {
			return false
		}
	}
	return true
}

// apiAllowed accepts gh api arguments that neither choose a method other
// than GET nor attach a body.
func apiAllowed(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-X" || a == "--method":
			if i+1 >= len(args) || !isGet(args[i+1]) {
				return false
			}
			i++
		case strings.HasPrefix(a, "--method="):
			if !isGet(strings.TrimPrefix(a, "--method=")) {
				return false
			}
		case strings.HasPrefix(a, "-X") && len(a) > 2:
			if !isGet(a[2:]) {
				return false
			}
		case a == "-f" || a == "-F" || a == "--field" || a == "--raw-field" || a == "--input":
			return false
		case strings.HasPrefix(a, "--field=") || strings.HasPrefix(a, "--raw-field=") || strings.HasPrefix(a, "--input="):
			return false
		}
	}
	return true
}

func isGet(method string) bool {
	return strings.EqualFold(method, "GET")
}

// GH runs gh args and returns the first limit lines of its output (limit <= 0
// keeps everything). A command Allowed refuses is not run and answers with
// the fallback; a failed command answers with whatever it printed, or with
// the fallback when it printed nothing.
func (p Probe) GH(ctx context.Context, args []string, limit int) string {
	if !Allowed(args) {
		return collect.Fallback("gh", args)
	}
	out, err := p.runner().Run(ctx, p.Root, "gh", args...)
	if err != nil && out == "" {
		return collect.Fallback("gh", args)
	}
	return collect.Truncate(out, limit)
}

// PRForBranch returns "#<number>: <title>" of the first open pull request
// whose head is branch, or collect.None when there is none, gh fails, or the
// branch is empty.
func (p Probe) PRForBranch(ctx context.Context, branch string) string {
	if branch == "" {
		return collect.None
	}
	out, err := p.runner().Run(ctx, p.Root, "gh",
		"pr", "list", "--head", branch, "--state", "open", "--json", "number,title")
	if err != nil {
		return collect.None
	}
	var prs []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
	}
	if err := json.Unmarshal([]byte(out), &prs); err != nil || len(prs) == 0 {
		return collect.None
	}
	return "#" + strconv.Itoa(prs[0].Number) + ": " + prs[0].Title
}

// RepoVisibility asks GitHub for the visibility of the github.com repository
// repo ("owner/name"): "PUBLIC", "PRIVATE" or "INTERNAL". The host is part of
// the question, so GH_HOST never sends it elsewhere.
func (p Probe) RepoVisibility(ctx context.Context, repo string) (string, error) {
	out, err := p.runner().Run(ctx, p.Root, "gh", "repo", "view", "github.com/"+repo, "--json", "visibility")
	if err != nil {
		return "", err
	}
	var v struct {
		Visibility string `json:"visibility"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return "", fmt.Errorf("gh repo view: %w", err)
	}
	return v.Visibility, nil
}

// ErrNotSetUp is returned by BranchPR when gh cannot answer here: gh is not
// installed, is logged out, or the repository has no GitHub remote.
var ErrNotSetUp = errors.New("gh is not set up")

// notSetUp reports whether err says gh cannot work in this directory. A
// deadline or cancellation never does.
func notSetUp(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 4 { // gh: authentication required
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "none of the git remotes") ||
		strings.Contains(msg, "no git remotes found")
}

// BranchPR is the pull request of branch, or nil with no error when the
// branch has none. One gh call lists the branch's latest pull requests in
// every state: the highest-numbered open one fills Number, Title, URL,
// PRState and Draft; with none open, the highest-numbered merged or closed
// one fills ClosedNumber, ClosedTitle and ClosedState. A pull request from
// another repository counts only when owner (the origin remote's owner,
// "" when unknown) holds that repository: a fork's branch of the same name
// is anyone's to open and close, and its title would reach the report.
// Titles are cut to one line of at most maxTitle runes. An empty branch has
// none. gh missing, logged out or without a GitHub remote is ErrNotSetUp;
// any other failure is its own error.
func (p Probe) BranchPR(ctx context.Context, branch, owner string) (*ctxdata.PR, error) {
	if branch == "" {
		return nil, nil
	}
	out, err := p.runner().Run(ctx, p.Root, "gh",
		"pr", "list", "--head", branch, "--state", "all", "--limit", "5",
		"--json", "number,title,url,state,isDraft,isCrossRepository,headRepositoryOwner")
	if err != nil {
		if notSetUp(err) {
			return nil, fmt.Errorf("%w: %v", ErrNotSetUp, err)
		}
		return nil, err
	}
	var prs []struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		URL     string `json:"url"`
		State   string `json:"state"`
		IsDraft bool   `json:"isDraft"`
		Fork    bool   `json:"isCrossRepository"`
		Head    struct {
			Login string `json:"login"`
		} `json:"headRepositoryOwner"`
	}
	if err := json.Unmarshal([]byte(out), &prs); err != nil {
		return nil, fmt.Errorf("gh pr list: %w", err)
	}
	if len(prs) == 0 {
		return nil, nil
	}
	// gh's order is not relied on: the highest number is the latest.
	open, latest := -1, -1
	for i, pr := range prs {
		if pr.Fork && (owner == "" || !strings.EqualFold(pr.Head.Login, owner)) {
			continue
		}
		if pr.State == "OPEN" {
			if open < 0 || pr.Number > prs[open].Number {
				open = i
			}
		} else if latest < 0 || pr.Number > prs[latest].Number {
			latest = i
		}
	}
	if open >= 0 {
		pr := prs[open]
		return &ctxdata.PR{Number: pr.Number, Title: title(pr.Title), URL: pr.URL, PRState: pr.State, Draft: pr.IsDraft}, nil
	}
	if latest < 0 {
		return nil, nil
	}
	pr := prs[latest]
	return &ctxdata.PR{ClosedNumber: pr.Number, ClosedTitle: title(pr.Title), ClosedState: pr.State}, nil
}

// maxTitle is the most runes of a pull request title the report keeps.
const maxTitle = 120

// title is a pull request title as one line: control characters and runs
// of white space become one space, and a title longer than maxTitle runes
// is cut, ending in "…". A title is written by whoever opened the pull
// request, so it must not start a line, or a section, of its own.
func title(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	if r := []rune(s); len(r) > maxTitle {
		s = string(r[:maxTitle-1]) + "…"
	}
	return s
}
