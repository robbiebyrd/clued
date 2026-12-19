package ctxsource

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
)

const (
	// verifyDays is how far back the verify source looks for check runs.
	verifyDays = 7
	// maxEditedNames bounds the file names a stale run lists.
	maxEditedNames = 5
)

// verifySource is the newest run of each build and test check the captured
// sessions ran in this repository, each marked stale when the code may have
// changed since it ran. It reads the sessions whose working directory is
// the repository's top level or the render directory: a run in another
// worktree tested other code. It is collected on every render, as
// staleness follows the working tree, which no fingerprint covers cheaply,
// and it is not warmed: it costs a few store round trips the SessionStart
// budget has no room for.
func verifySource(d Deps, o Options) Source {
	return Source{
		Name: "verify", Field: "Verify",
		Rule:    Rule{Always: true},
		Timeout: d.storeTimeout(),
		New:     func() ctxdata.Value { return &ctxdata.Verify{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Checks == nil || o.NoStore {
				return disabled(&ctxdata.Verify{Days: verifyDays}, collect.StoreDisabled), nil
			}
			top := ""
			if d.Git != nil {
				var err error
				if top, err = d.Git.TopLevel(ctx); err != nil && !errors.Is(err, gitprobe.ErrNotRepo) {
					return nil, err
				}
			}
			dirs := []string{}
			if top != "" {
				dirs = append(dirs, top)
			}
			if root := filepath.Clean(d.Root); root != top {
				dirs = append(dirs, root)
			}
			runs, edits, err := d.Checks.Checks(ctx, dirs, verifyDays*24*time.Hour)
			if err != nil {
				return nil, err
			}
			v := &ctxdata.Verify{Days: verifyDays, Runs: runs}
			if len(runs) == 0 {
				return fresh(v), nil
			}
			var mtimes map[string]time.Time
			var moves []gitprobe.HeadMove
			if top != "" {
				if mtimes, err = changedMTimes(ctx, d.Git, top); err != nil {
					return nil, err
				}
				oldest := runs[0].At
				for _, r := range runs[1:] {
					if r.At.Before(oldest) {
						oldest = r.At
					}
				}
				if moves, err = d.Git.HeadMovesSince(ctx, oldest); err != nil {
					return nil, err
				}
			}
			v.Runs = markStale(runs, edits, mtimes, moves)
			return fresh(v), nil
		},
		Sentinel: storeSentinel("VERIFY"),
	}
}

// changedMTimes is the modification time of each file git status reports
// changed, by its path relative to top. A changed file that is gone was
// deleted, which changes the code now. A file that cannot be checked
// otherwise is an error: a run must not be reported current because its
// staleness could not be read.
func changedMTimes(ctx context.Context, git *gitprobe.Probe, top string) (map[string]time.Time, error) {
	changed, err := git.Changed(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	mtimes := make(map[string]time.Time, len(changed))
	for _, p := range changed {
		// git prints paths relative to the top level; one that would leave
		// it is not a file of this working tree.
		rel := filepath.FromSlash(strings.TrimSuffix(p, "/"))
		if !filepath.IsLocal(rel) {
			continue
		}
		fi, err := os.Lstat(filepath.Join(top, rel))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			mtimes[p] = now
		case err != nil:
			return nil, fmt.Errorf("verify: %w", err)
		default:
			mtimes[p] = fi.ModTime()
		}
	}
	return mtimes, nil
}

// isCommit reports whether a reflog action only recorded a commit of the
// code already in the working tree, which leaves a check's result valid.
// Every other move (checkout, pull, reset, rebase, merge, a merge commit,
// cherry-pick) changes the code without an edit.
func isCommit(action string) bool {
	return action == "commit" || action == "commit (amend)" || action == "commit (initial)"
}

// docGlobs are the plan and story documents, whose changes never make a
// check stale.
var docGlobs = append(slices.Clone(planGlob), storyGlob...)

// moveName is how a stale reason names a reflog action: a commit the
// reflog qualifies ("commit (merge)", "commit (cherry-pick)") by its
// qualifier, anything else as it is.
func moveName(action string) string {
	if q, ok := strings.CutPrefix(action, "commit ("); ok {
		return strings.TrimSuffix(q, ")")
	}
	return action
}

// markStale marks each run stale when, after it ran, a captured edit was
// made, a changed file was modified (mtimes, by path) or HEAD moved by
// anything but a commit (moves, newest first). A run's status is kept: a
// stale failure is still a failure. The files are counted and named by
// base name, newest first, the first maxEditedNames of them listed; a
// captured edit and a changed file of the same name count once. When HEAD
// moved the reason names the newest such move first, then the edits.
func markStale(runs []ctxdata.CheckRun, edits []ctxdata.Edit, mtimes map[string]time.Time, moves []gitprobe.HeadMove) []ctxdata.CheckRun {
	type change struct {
		name string
		at   time.Time
	}
	changes := make([]change, 0, len(edits)+len(mtimes))
	for _, e := range edits {
		changes = append(changes, change{filepath.Base(filepath.FromSlash(e.File)), e.At})
	}
	for p, at := range mtimes {
		// A plan or story document changes with every status or checkbox
		// the mind-palace tools set; it is no code a check ran over.
		if _, doc := docFile(p, docGlobs); doc {
			continue
		}
		changes = append(changes, change{filepath.Base(filepath.FromSlash(p)), at})
	}
	// Newest first; equal times by name, so the listing does not follow
	// the map's order.
	slices.SortFunc(changes, func(a, b change) int {
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})

	out := make([]ctxdata.CheckRun, len(runs))
	for i, r := range runs {
		r.Stale, r.StaleReason, r.EditsSince, r.EditedSince = false, "", 0, nil
		seen := map[string]bool{}
		for _, c := range changes {
			if !c.at.After(r.At) {
				break
			}
			if seen[c.name] {
				continue
			}
			seen[c.name] = true
			r.EditsSince++
			if len(r.EditedSince) < maxEditedNames {
				r.EditedSince = append(r.EditedSince, c.name)
			}
		}
		var reasons []string
		for _, m := range moves {
			if m.At.After(r.At) && !isCommit(m.Action) {
				reasons = append(reasons, "HEAD moved ("+moveName(m.Action)+")")
				break
			}
		}
		switch r.EditsSince {
		case 0:
		case 1:
			reasons = append(reasons, "1 file edited since")
		default:
			reasons = append(reasons, fmt.Sprintf("%d files edited since", r.EditsSince))
		}
		r.Stale, r.StaleReason = len(reasons) > 0, strings.Join(reasons, "; ")
		out[i] = r
	}
	return out
}
