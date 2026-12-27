package ctxsource

import (
	"context"
	"path/filepath"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

// linksSource is the tickets, pull requests and documents linked to the
// current work: those of the captured sessions that started on the
// checked-out branch, in any worktree, and of the current session. On the
// default branch, a detached HEAD or outside a repository it is the current
// session and the newest other one of the directory, as the default branch
// holds everyone's work. It is collected on every render, since a prompt can
// add a link at any time, and it is not warmed.
func linksSource(d Deps, o Options) Source {
	return Source{
		Name: "links", Field: "Links",
		Rule:    Rule{Always: true},
		Timeout: d.storeTimeout(),
		New:     func() ctxdata.Value { return &ctxdata.Links{} },
		Collect: func(ctx context.Context) (ctxdata.Value, error) {
			if d.Links == nil || o.NoStore {
				return disabled(&ctxdata.Links{}, collect.StoreDisabled), nil
			}
			branch := ""
			if d.Git != nil {
				// Without git's answer the links are those of the directory.
				if branch = d.Git.Branch(ctx); branch != "" && branch == d.Git.DefaultBranch(ctx) {
					branch = ""
				}
			}
			found, err := d.Links.Links(ctx, filepath.ToSlash(d.Root), branch, d.sessionID())
			if err != nil {
				return nil, err
			}
			out := &ctxdata.Links{Branch: branch, Items: make([]ctxdata.Link, 0, len(found))}
			for _, l := range found {
				out.Items = append(out.Items, SafeLink(l))
			}
			return fresh(out), nil
		},
		Sentinel: storeSentinel("LINKS"),
	}
}

// safeURLMax is the longest address shown; a cut one opens nothing, so it is
// longer than what an artifact's address has.
const safeURLMax = 500

// SafeLink returns l with every field passed through SafeField: a title or
// an address comes from a prompt or another program and is data.
func SafeLink(l ctxdata.Link) ctxdata.Link {
	for _, f := range []*string{&l.Kind, &l.Provider, &l.Source, &l.SessionID} {
		*f, _ = SafeField(*f, SafeNameMax)
	}
	for _, f := range []*string{&l.ID, &l.Title} {
		*f, _ = SafeField(*f, SafePathMax)
	}
	l.URL, _ = SafeField(l.URL, safeURLMax)
	return l
}
