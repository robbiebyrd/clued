package ctxsource

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxcache"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/fingerprint"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
)

// touchesMaxAge bounds a cached touches value: sessions write files all the
// time, in other worktrees too, and no stamp on this machine sees that.
const touchesMaxAge = 30 * time.Second

// touchesSource is the captured sessions that edited the files the branch
// changed since its merge base, matched across every session of the git
// origin (worktrees and other clones included) through Deps.Touches. The
// branch's base and changed paths come from the same probe calls as the
// changes source.
func touchesSource(d Deps, o Options) Source {
	return Source{
		Name: "touches", Field: "Touches",
		Rule: Rule{MaxAge: touchesMaxAge, Fingerprint: func(context.Context) (string, bool) {
			// HEAD and the refs name the base and the changed paths; the
			// session stamp moves when a session or memory is deleted here.
			git, ok := fingerprint.Git(d.Root)
			if !ok {
				return "", false
			}
			return fingerprint.Join(git, strconv.FormatBool(o.NoStore || d.Touches == nil), d.ServerURL, d.account(),
				ctxcache.StampSum(d.ConfigDir, "session")), true
		}},
		Timeout: d.storeTimeout(),
		New:     func() ctxdata.Value { return &ctxdata.Touches{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Touches == nil || o.NoStore {
				return disabled(&ctxdata.Touches{}, collect.StoreDisabled), nil
			}
			// With no base, or nothing changed against it, no session can
			// have edited the branch: that is an answer, not a failure.
			none := func() (ctxdata.Value, error) { return fresh(&ctxdata.Touches{}), nil }
			if d.Git == nil {
				return none()
			}
			ref, _, _, at, ok, err := branchBase(ctx, d.Git)
			if err != nil {
				return nil, err
			}
			if !ok {
				return none()
			}
			files, err := d.Git.NumStat(ctx, ref)
			if errors.Is(err, gitprobe.ErrNotRepo) {
				return none()
			}
			if err != nil {
				return nil, err
			}
			paths := make([]string, 0, len(files))
			for _, f := range files {
				// A session may have edited a renamed file under its old
				// name, before the branch moved it.
				paths = append(paths, f.Path)
				if f.OldPath != "" {
					paths = append(paths, f.OldPath)
				}
			}
			if len(paths) == 0 {
				return none()
			}
			items, err := d.Touches.Touches(ctx, filepath.ToSlash(d.Root), paths, at)
			if err != nil {
				return nil, err
			}
			return fresh(&ctxdata.Touches{Items: items}), nil
		},
		Sentinel: storeSentinel("TOUCHES"),
	}
}
