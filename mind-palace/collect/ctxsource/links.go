package ctxsource

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/kind"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
)

// linksSource is the tickets, pull requests and documents, and clued's stories
// and plans, linked to the current work: those of the captured sessions that started on the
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
			var stories, plans []string
			for _, l := range found {
				switch l.Kind {
				case links.KindStory:
					stories = append(stories, l.ID)
				case links.KindPlan:
					plans = append(plans, l.ID)
				default:
					out.Items = append(out.Items, SafeLink(l))
				}
			}
			out.Stories = d.linkedDocs(ctx, o, kind.Story, stories)
			out.Plans = d.linkedDocs(ctx, o, kind.Plan, plans)
			return fresh(out), nil
		},
		Sentinel: storeSentinel("LINKS"),
	}
}

// linkedDocs are the documents of ids as they are now, in the order of ids. One
// that the project does not hold (deleted, or another repository's) is left
// out. When the project's documents cannot be read, the ids are all there is to
// tell.
func (d Deps) linkedDocs(ctx context.Context, o Options, kind string, ids []string) []ctxdata.DocSummary {
	if len(ids) == 0 {
		return nil
	}
	if lookup, ok := d.Docs.(DocLookup); ok && !o.NoDocs {
		if docs, err := lookup.Summaries(ctx, kind, ids); err == nil {
			slices.SortStableFunc(docs, func(a, b ctxdata.DocSummary) int {
				return slices.Index(ids, a.ID) - slices.Index(ids, b.ID)
			})
			return docs
		}
	}
	out := make([]ctxdata.DocSummary, 0, len(ids))
	for _, id := range ids {
		id, _ = SafeField(id, SafeNameMax)
		out = append(out, ctxdata.DocSummary{ID: id})
	}
	return out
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
