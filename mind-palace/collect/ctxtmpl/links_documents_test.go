package ctxtmpl

import (
	"fmt"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
)

func TestLinkedStoriesAndPlansAreShown(t *testing.T) {
	data := populated()
	var stories []ctxdata.DocSummary
	for i := range 4 {
		stories = append(stories, ctxdata.DocSummary{ID: fmt.Sprintf("000%d-abc", i), Type: "feat", Status: "complete", Title: "Done"})
	}
	links := ctxdata.Links{Stories: stories, Plans: []ctxdata.DocSummary{{ID: "0009-pln"}}, Items: []ctxdata.Link{{Kind: "ticket", ID: "ACME-1"}}}
	data["Links"] = fresh(links)

	work, _ := Loader{}.Load("work")
	got := doRender(t, work, data, nil, 0).Text
	if !strings.Contains(got, "links:\n  story: 0000-abc [feat/complete] Done\n") || !strings.Contains(got, "\n  plan: 0009-pln\n  ticket: ACME-1\n") {
		t.Errorf("work:\n%s", got)
	}
	if strings.Contains(got, "0003-abc") {
		t.Errorf("work shows more than three stories:\n%s", got)
	}
	prime, _ := Loader{}.Load("prime")
	got = doRender(t, prime, data, nil, 0).Text
	if !strings.Contains(got, "=== LINKS ===\nstory: 0000-abc [feat/complete] Done\n") ||
		!strings.Contains(got, "\nstory: 0003-abc [feat/complete] Done\nplan: 0009-pln\nticket: ACME-1\n\n=== MEMORY") {
		t.Errorf("prime:\n%s", got)
	}
	data["Links"] = fresh(ctxdata.Links{})
	if got = doRender(t, prime, data, nil, 0).Text; !strings.Contains(got, "=== LINKS ===\nnone\n") {
		t.Errorf("prime without links:\n%s", got)
	}
}
