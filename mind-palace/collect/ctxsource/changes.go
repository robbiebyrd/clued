package ctxsource

import (
	"context"
	"errors"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
	"github.com/robbiebyrd/clued/mind-palace/model"
)

const (
	// changesCommitCap and changesFileCap bound the lists the changes
	// source keeps; the line totals still count every file.
	changesCommitCap = 50
	changesFileCap   = 100

	// deletedStatus is the status of a document the branch changed that
	// the store no longer holds.
	deletedStatus = "deleted"
)

// changesSource is the branch's own commits and changed files against the
// base the git source uses, and the stories and plans among those files.
// It is two git calls past the base and is collected on every render: no
// fingerprint covers it more cheaply than collecting it.
func changesSource(d Deps, o Options) Source {
	return Source{
		Name: "changes", Field: "Changes",
		Rule: Rule{Always: true},
		New:  func() ctxdata.Value { return &ctxdata.Changes{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			noBase := func() (ctxdata.Value, error) {
				return disabled(&ctxdata.Changes{}, collect.Fallback("BRANCH", nil)), nil
			}
			if d.Git == nil {
				return noBase()
			}
			// The repository vanishing mid-collection is "no base" in every
			// step; any other failure is the source's.
			fail := func(err error) (ctxdata.Value, error) {
				if errors.Is(err, gitprobe.ErrNotRepo) {
					return noBase()
				}
				return nil, err
			}
			ref, short, mergeBase, at, ok, err := branchBase(ctx, d.Git)
			if err != nil {
				return fail(err)
			}
			if !ok {
				return noBase()
			}
			c := &ctxdata.Changes{BaseRef: short, MergeBase: mergeBase, MergeBaseTime: at}
			if c.Commits, c.MoreCommits, err = d.Git.CommitsBetween(ctx, ref, changesCommitCap); err != nil {
				return fail(err)
			}
			files, err := d.Git.NumStat(ctx, ref)
			if err != nil {
				return fail(err)
			}
			for _, f := range files {
				c.Added += f.Added
				c.Removed += f.Removed
			}
			c.Files = files
			if len(files) > changesFileCap {
				c.Files, c.MoreFiles = files[:changesFileCap], true
			}
			var lookup DocLookup
			if !o.NoDocs {
				lookup, _ = d.Docs.(DocLookup)
			}
			// Every changed file is matched, not only the listed ones: a
			// story past the cap is still one the branch touched.
			c.Stories = changedDocs(ctx, lookup, "story", storyGlob, files)
			c.Plans = changedDocs(ctx, lookup, "plan", planGlob, files)
			return fresh(c), nil
		},
		Sentinel: fallbackSentinel("BRANCH"),
	}
}

// branchBase is the base the branch is compared with, as the git source
// picks it: the default branch's ref, full (refs/remotes/origin/main) and
// short (origin/main), with the merge base of HEAD and that ref, abbreviated,
// and its commit time. ok is false, with no error, when there is no base:
// not a repository, a detached HEAD, no default branch, no ref for it, or
// no common history with it. Any other failure is an error.
func branchBase(ctx context.Context, git *gitprobe.Probe) (ref, short, mergeBase string, at time.Time, ok bool, err error) {
	none := func(err error) (string, string, string, time.Time, bool, error) {
		if errors.Is(err, gitprobe.ErrNotRepo) {
			err = nil
		}
		return "", "", "", time.Time{}, false, err
	}
	branch, err := git.CurrentBranch(ctx)
	if err != nil || branch == "" {
		return none(err)
	}
	name, err := git.DefaultBranchName(ctx)
	if err != nil || name == "" {
		return none(err)
	}
	if ref, short, err = baseRef(ctx, git, name); err != nil || ref == "" {
		return none(err)
	}
	if mergeBase, at, err = git.MergeBase(ctx, ref, "HEAD"); err != nil || mergeBase == "" {
		return none(err)
	}
	return ref, short, mergeBase, at, true, nil
}

// changedDocs is the documents of kind among files, by id: those whose
// path, old or new, is a document file name (AAAA-BBB-type-slug.md) in the
// kind's directory or its archive. Each is the lookup's summary; one the
// lookup does not return is gone from the store and is "deleted". Without
// a lookup, or when it fails, each is what its file name says, with no
// status: the branch did change them, whatever the store can tell.
func changedDocs(ctx context.Context, lookup DocLookup, kind string, globs []string, files []ctxdata.FileChange) []ctxdata.DocSummary {
	named := map[string]ctxdata.DocSummary{}
	for _, f := range files {
		for _, p := range []string{f.Path, f.OldPath} {
			if s, ok := docFile(p, globs); ok {
				if _, seen := named[s.ID]; !seen {
					named[s.ID] = s
				}
			}
		}
	}
	if len(named) == 0 {
		return nil
	}
	ids := make([]string, 0, len(named))
	for id := range named {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	stored := map[string]ctxdata.DocSummary{}
	found := false
	if lookup != nil {
		if docs, err := lookup.Summaries(ctx, kind, ids); err == nil {
			found = true
			for _, s := range docs {
				stored[s.ID] = s
			}
		}
	}
	out := make([]ctxdata.DocSummary, 0, len(ids))
	for _, id := range ids {
		s, ok := stored[id]
		if !ok {
			s = named[id]
			if found {
				s.Status = deletedStatus
			}
		}
		out = append(out, s)
	}
	return out
}

// docFile reads a document's id, type and title from a changed path when
// the path is a document file in one of the globs' directories or their
// archive/ subdirectory. The title is the file name's slug with spaces, as
// near to the title as a file name holds.
func docFile(p string, globs []string) (ctxdata.DocSummary, bool) {
	if p == "" {
		return ctxdata.DocSummary{}, false
	}
	dir := path.Dir(p)
	for _, g := range globs {
		gdir := path.Dir(g)
		if dir != gdir && dir != gdir+"/archive" {
			continue
		}
		if id, typ, slug, ok := model.ParseFileName(path.Base(p)); ok {
			return ctxdata.DocSummary{ID: id, Type: typ, Title: strings.ReplaceAll(slug, "-", " ")}, true
		}
	}
	return ctxdata.DocSummary{}, false
}
