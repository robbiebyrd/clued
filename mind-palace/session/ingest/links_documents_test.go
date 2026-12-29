package ingest

import (
	"context"
	"fmt"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
)

// noDocuments is a real store in front of a server from before the stories and
// plans among the links: it refuses a call that has any.
type noDocuments struct{ session.Store }

func (s noDocuments) SetSessionMeta(ctx context.Context, account, id string, fields session.Doc) error {
	for _, v := range fields.Map(session.LinksField) {
		if kind := v.(session.Doc)["kind"]; kind == links.KindStory || kind == links.KindPlan {
			return fmt.Errorf("%w: 400", session.ErrLinksUnsupported)
		}
	}
	return s.Store.SetSessionMeta(ctx, account, id, fields)
}

func TestStoriesAreKeptOnTheSession(t *testing.T) {
	prompt := session.Doc{"session_id": "s1", "hook_event_name": "UserPromptSubmit", "clued_agent": "claude-code", "prompt": "Fix ACME-1 as story 0321-lz8 says"}
	for name, c := range map[string]struct {
		store func(session.Store) session.Store
		want  int
	}{
		"a store that knows them": {func(s session.Store) session.Store { return s }, 2},
		"an older server":         {func(s session.Store) session.Store { return noDocuments{s} }, 1},
	} {
		f := newFixture(t) // fails on any log output
		f.svc.Links, f.svc.Store = &links.Scanner{}, c.store(f.store)
		f.handle(t, prompt)
		got := links.Of(nil, sessionDoc(f.store, "s1"))
		if len(got) != c.want || got[0].ID != "ACME-1" {
			t.Errorf("%s: links = %+v", name, got)
		}
	}
}
