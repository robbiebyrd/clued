package query

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// branchTouchPaths bounds the paths one BranchTouches regex names, so
	// a branch that changed thousands of files still makes a regex a
	// store accepts.
	branchTouchPaths = 100
	// branchTouchLimit bounds the sessions BranchTouches returns.
	branchTouchLimit = 10
)

// BranchTouchesArgs name a branch's changes: the repository's git origin,
// the paths the branch changed, relative to the repository root, and the
// time it left its base (the merge base's commit time).
type BranchTouchesArgs struct {
	GitOrigin string
	Paths     []string
	Since     time.Time
}

// BranchTouches returns the sessions of the git origin that touched any of
// the paths after Since, the one that touched them most recently first, at
// most ten. A path matches a captured file path that is the path itself or
// ends in "/" and the path, so a session in another worktree, or another
// clone, of the same origin counts: a session's recorded branch is only the
// one it started on, so it is not used. Only the first hundred paths are
// asked about. No origin or no paths returns none without a store call.
func (s *Service) BranchTouches(ctx context.Context, args BranchTouchesArgs) ([]FileSession, error) {
	if args.GitOrigin == "" || len(args.Paths) == 0 {
		return []FileSession{}, nil
	}
	paths := args.Paths
	if len(paths) > branchTouchPaths {
		paths = paths[:branchTouchPaths]
	}
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = regexp.QuoteMeta(p)
	}
	// FileHistory orders sessions by their newest matching event, which is
	// their LastTouch, so its first ten are the ten newest: the ones Since
	// drops are at the end, and asking for more would only cost a session
	// lookup each.
	touched, err := s.FileHistory(ctx, FileHistoryArgs{
		Path:      `(^|/)(?:` + strings.Join(quoted, "|") + `)$`,
		GitOrigin: "^" + regexp.QuoteMeta(args.GitOrigin) + "$",
		Limit:     branchTouchLimit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]FileSession, 0, len(touched))
	for _, fs := range touched {
		if fs.LastTouch.After(args.Since) {
			out = append(out, fs)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastTouch.After(out[j].LastTouch) })
	return out, nil
}
