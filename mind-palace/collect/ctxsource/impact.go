package ctxsource

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/remotecode"
	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/fingerprint"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/codeapi"
)

const (
	// impactMaxAge bounds a cached impact: the answer follows the code,
	// which the git fingerprint does not see while it is uncommitted, and
	// the indexer.
	impactMaxAge = 60 * time.Second
	// impactTokens is the answer's token budget: the items come exported
	// first, then by their callers outside the change, so a cut keeps
	// those that matter most.
	impactTokens = 6000
	// impactCallers is how many callers each changed symbol lists; the
	// others are counted.
	impactCallers = 5

	// The impact source's sentinels when it is switched off.
	impactNoServer = "needs a clued server with the code graph"
	impactNoGraph  = "code graph not available"
	impactNoBase   = "no base branch to compare with"
)

// impactSource is the symbols the branch changed against its base, the
// working tree's uncommitted edits included, with their callers outside
// the changed files: one git diff for the changed line ranges
// (gitprobe.DiffRanges) and one graph/impact call over the current
// session's view. The symbols the graph reports deleted are kept only when
// their name is on a removed line of their file: the graph's base is the
// default branch as pushed, so a symbol it added after the merge base is
// missing from the branch without the branch having deleted it. It is
// cached 60 seconds under the git fingerprint and is not warmed.
func impactSource(d Deps, o Options) Source {
	return Source{
		Name: "impact", Field: "Impact",
		Rule: Rule{MaxAge: impactMaxAge, Fingerprint: func(context.Context) (string, bool) {
			sum, ok := fingerprint.Git(d.Root)
			if !ok {
				return "", false
			}
			return fingerprint.Join(sum, strconv.FormatBool(d.Graph == nil), d.ServerURL, d.account(), d.sessionID()), true
		}},
		Timeout:  d.storeTimeout(),
		New:      func() ctxdata.Value { return &ctxdata.Impact{} },
		Collect:  func(ctx context.Context) (ctxdata.Value, error) { return collectImpact(ctx, d, o) },
		Sentinel: graphSentinel,
	}
}

func collectImpact(ctx context.Context, d Deps, o Options) (ctxdata.Value, error) {
	if d.Graph == nil {
		return disabled(&ctxdata.Impact{}, impactNoServer), nil
	}
	noBase := func() (ctxdata.Value, error) { return disabled(&ctxdata.Impact{}, impactNoBase), nil }
	if d.Git == nil {
		return noBase()
	}
	fail := func(err error) (ctxdata.Value, error) {
		if errors.Is(err, gitprobe.ErrNotRepo) {
			return noBase()
		}
		return nil, err
	}
	short, mergeBase, ok, err := DiffBase(ctx, d.Git)
	if err != nil {
		return fail(err)
	}
	if !ok {
		return noBase()
	}
	branch, err := d.Git.CurrentBranch(ctx)
	if err != nil {
		return fail(err)
	}
	files, more, err := d.Git.DiffRanges(ctx, mergeBase)
	if err != nil {
		return fail(err)
	}
	imp := &ctxdata.Impact{Base: short, MoreFiles: more}
	change := NewImpactChange(files)
	body := codeapi.ImpactBody{Files: change.Files, Limit: impactCallers, MaxTokens: impactTokens}
	imp.Files = len(body.Files)
	if imp.Files == 0 {
		return fresh(imp), nil
	}

	// The current session's overlay on the branch, else the branch: the
	// session is the one the render was given, else the newest captured
	// here.
	sessionID := d.sessionID()
	if sessionID == "" && d.Sessions != nil && !o.NoStore {
		if snap, err := d.Sessions.Current(ctx, filepath.ToSlash(d.Root)); err == nil && snap != nil {
			sessionID = snap.SessionID
		}
	}
	body.View = &codeapi.ViewBody{Ref: branch}
	if sessionID != "" {
		body.View.SessionID = sessionID
	}
	res, err := d.Graph.Impact(ctx, body)
	if sessionID != "" && errors.Is(err, remotecode.ErrUnknownSession) {
		// The graph holds no worktree of the session (code sync off): the
		// pushed branch, without the session's local edits.
		body.View = &codeapi.ViewBody{Ref: branch}
		res, err = d.Graph.Impact(ctx, body)
		imp.Note = "the code graph does not know session " + shortID(sessionID) +
			" (code sync off for this worktree?): branch " + branch + " without its local edits"
	}
	if errors.Is(err, remotecode.ErrUnsupported) {
		return disabled(&ctxdata.Impact{}, impactNoGraph), nil
	}
	if err != nil {
		return nil, graphFailure(err)
	}

	imp.Status, imp.View = res.Status, viewLine(res.View)
	imp.Unindexed, imp.Truncated = res.Unindexed, res.Truncated
	for _, it := range res.Items {
		if !change.Keep(it) {
			continue
		}
		item := ctxdata.ImpactItem{
			Kind: it.Symbol.Kind, Name: it.Symbol.Name, Location: it.Symbol.Location, Exported: it.Symbol.Exported,
			Deleted: it.Deleted, InChanged: it.InChanged, More: it.More,
		}
		for _, c := range it.Callers {
			item.Callers = append(item.Callers, ctxdata.ImpactCaller{
				Relation: string(c.Relation), Name: cmp.Or(c.From.QualName, c.From.Name), Location: c.Location,
			})
		}
		if len(item.Callers) == 0 && item.More == 0 {
			imp.Contained++
		}
		imp.Items = append(imp.Items, item)
	}
	return fresh(imp), nil
}

// DiffBase is the base the changes and impact sources compare the branch
// with: the default branch's ref, short (origin/main), and the merge base
// of HEAD with it, abbreviated. ok is false, with no error, when there is
// no base: not a repository, a detached HEAD, no default branch, no ref
// for it, or no common history with it. The code_impact tool
// (session/sessionmcp) diffs against it too.
func DiffBase(ctx context.Context, git *gitprobe.Probe) (short, mergeBase string, ok bool, err error) {
	_, short, mergeBase, _, ok, err = branchBase(ctx, git)
	return short, mergeBase, ok, err
}

// ImpactChange is a diff (gitprobe.DiffRanges) as graph/impact takes it:
// the files of the request, and the removed lines the answer's deleted
// symbols are checked against. The impact source and the code_impact tool
// (session/sessionmcp) build their requests and filter their answers with
// it.
type ImpactChange struct {
	// Files are the diff's files the route accepts: a path code.ValidPath
	// refuses is left out (it costs that path, not the request), an old
	// path it refuses is dropped (it costs the rename's deletions).
	Files []codeapi.ImpactFile
	// byOldPath is each file under its path at the base, where the graph
	// locates the symbols it deleted.
	byOldPath map[string]ctxdata.FileRanges
}

// NewImpactChange is the request's side of files.
func NewImpactChange(files []ctxdata.FileRanges) ImpactChange {
	c := ImpactChange{Files: []codeapi.ImpactFile{}, byOldPath: map[string]ctxdata.FileRanges{}}
	for _, f := range files {
		if !code.ValidPath(f.Path) {
			continue
		}
		old := f.OldPath
		if !code.ValidPath(old) {
			old = ""
		}
		c.Files = append(c.Files, codeapi.ImpactFile{Path: f.Path, OldPath: old, Ranges: f.Ranges, Deleted: f.Deleted})
		c.byOldPath[cmp.Or(old, f.Path)] = f
	}
	return c
}

// Keep reports whether an item of the answer is kept: every changed
// symbol, and a symbol the graph says is deleted only when the diff
// removed it, its name being on a removed line of the file at its
// location's path (its path at the base). The graph's base is the default
// branch as pushed, so a symbol it added after the merge base is missing
// from the branch without the branch having deleted it; and a symbol of a
// file the diff does not hold was not deleted by it.
func (c ImpactChange) Keep(it codeapi.ImpactItem) bool {
	if !it.Deleted {
		return true
	}
	f, ok := c.byOldPath[locationPath(it.Symbol.Location)]
	return ok && f.Removed(it.Symbol.Name)
}

// locationPath is the path of a location the graph wrote ("path",
// "path:line" or "path:start-end").
func locationPath(loc string) string {
	i := strings.LastIndexByte(loc, ':')
	if i < 0 {
		return loc
	}
	if strings.Trim(loc[i+1:], "0123456789-") != "" || i+1 == len(loc) {
		return loc
	}
	return loc[:i]
}

// viewLine says what an answer read: the session's overlay, a branch, or
// the default branch.
func viewLine(v codeapi.ViewInfo) string {
	switch {
	case v.Session != "":
		s := "session " + shortID(v.Session)
		if v.Ref != "" {
			s += " on branch " + v.Ref
		}
		return s
	case v.Ref != "":
		return "branch " + v.Ref
	}
	return "the default branch"
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// graphError is a failure of the code graph. Error is its cause, short,
// which the report's footer prints; the failure it wraps still matches
// errors.Is.
type graphError struct {
	cause string
	err   error
}

func (e *graphError) Error() string { return e.cause }
func (e *graphError) Unwrap() error { return e.err }

// graphFailure words a graph call's failure by its cause: the server
// unreachable, the token or project refused, the graph down, the code not
// indexed, or the status of any other refusal. A deadline passes through:
// the engine reports it as a timeout.
func graphFailure(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	var re *remotecode.Error
	var ue *url.Error
	cause := "failed"
	switch {
	case errors.Is(err, remote.ErrUnauthorized):
		cause = "unauthorized"
	case errors.Is(err, remote.ErrForbidden), errors.Is(err, remotecode.ErrForbidden):
		cause = "forbidden"
	case errors.Is(err, remotecode.ErrUnavailable):
		cause = "graph down"
	case errors.Is(err, code.ErrNotFound):
		cause = "not indexed"
	case errors.Is(err, code.ErrInvalid):
		cause = "request refused"
	case errors.As(err, &re):
		cause = "server error " + strconv.Itoa(re.Status())
	case errors.As(err, &ue):
		cause = "unreachable"
	}
	return &graphError{cause: cause, err: err}
}

// graphSentinel is the impact source's Sentinel: the graph's failure by
// its cause, the section's fallback for a git failure, the render budget
// or a panic.
func graphSentinel(err error) string {
	var g *graphError
	switch {
	case errors.Is(err, ErrBudget), errors.Is(err, ErrPanic):
	case errors.As(err, &g):
		return "code graph unavailable (" + g.cause + ")"
	case errors.Is(err, context.DeadlineExceeded):
		return "unavailable (timeout)"
	}
	return collect.Fallback("IMPACT", nil)
}
