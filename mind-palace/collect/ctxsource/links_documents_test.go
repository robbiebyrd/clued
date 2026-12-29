package ctxsource

import (
	"errors"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

func ids(docs []ctxdata.DocSummary) string {
	out := ""
	for _, d := range docs {
		out += d.ID + "[" + d.Status + "] "
	}
	return out
}

func TestLinkedStoriesAndPlansAreReadFromTheProject(t *testing.T) {
	src := &fakeLinks{items: []ctxdata.Link{
		{Kind: "story", ID: "0009-new"}, {Kind: "ticket", ID: "ACME-1"}, {Kind: "story", ID: "0001-old"},
		{Kind: "plan", ID: "0003-pln"}, {Kind: "story", ID: "0005-els"},
	}}
	docs := &fakeLookup{docs: map[string][]ctxdata.DocSummary{
		"story": {{ID: "0001-old", Status: "complete"}, {ID: "0009-new", Status: "in_progress"}},
		"plan":  {{ID: "0003-pln", Status: "ready"}},
	}}
	collect := func(o Options) *ctxdata.Links {
		t.Helper()
		l := collectOne(t, New(Deps{Root: t.TempDir(), Links: src, Docs: docs}, o), "links").(*ctxdata.Links)
		if l.State != ctxdata.Fresh || len(l.Items) != 1 || l.Items[0].ID != "ACME-1" {
			t.Errorf("links = %+v", l)
		}
		return l
	}
	// In the order of the links; 0005-els is not of this project.
	l := collect(Options{})
	if got := ids(l.Stories) + "| " + ids(l.Plans); got != "0009-new[in_progress] 0001-old[complete] | 0003-pln[ready] " {
		t.Errorf("documents = %s", got)
	}
	const bare = "0009-new[] 0001-old[] 0005-els[] | 0003-pln[] "
	l = collect(Options{NoDocs: true})
	if got := ids(l.Stories) + "| " + ids(l.Plans); got != bare {
		t.Errorf("without documents = %s", got)
	}
	docs.err = errors.New("boom")
	l = collect(Options{})
	if got := ids(l.Stories) + "| " + ids(l.Plans); got != bare {
		t.Errorf("documents that cannot be read = %s", got)
	}
}
