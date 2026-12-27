package sessionsource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func TestLinksOfTheBranchInEveryWorktree(t *testing.T) {
	ctx := context.Background()
	const origin = "git@github.com:o/r.git"
	prev, prevNow := Origin, now
	Origin = func(context.Context, string) string { return origin }
	now = func() time.Time { return t0.Add(time.Hour) }
	t.Cleanup(func() { Origin, now = prev, prevNow })

	st := memsession.New()
	for id, s := range map[string]session.Session{
		"ACME-1": {SessionID: "wt", Cwd: "/p/r-wt", GitBranch: "feat"},
		"ACME-2": {SessionID: "main", Cwd: "/p/r", GitBranch: "main"},
	} {
		s.AccountID, s.GitOrigin, s.LastSeen = testAccount, origin, t0
		if err := st.UpsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		if err := st.SetSessionMeta(ctx, testAccount, s.SessionID, links.Fields([]links.Link{{Kind: links.KindTicket, ID: id, Source: links.SourcePrompt}}, t0)); err != nil {
			t.Fatal(err)
		}
	}
	src := New(connectTo(st), testAccount)
	defer src.Close(ctx)
	for branch, want := range map[string]string{"feat": "ACME-1", "": "ACME-2"} {
		got, err := src.Links(ctx, "/p/r", branch, "")
		if err != nil || len(got) != 1 || got[0].ID != want || got[0].Source != links.SourcePrompt || !got[0].SeenAt.Equal(t0) {
			t.Errorf("branch %q: %+v, %v; want %s", branch, got, err, want)
		}
	}
}

func TestLinksReportsAConnectFailure(t *testing.T) {
	boom := errors.New("boom")
	src := New(func(context.Context) (session.Store, error) { return nil, boom }, testAccount)
	if _, err := src.Links(context.Background(), "/p/r", "", ""); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	if got, err := src.Links(context.Background(), "", "", ""); got != nil || err != nil {
		t.Errorf("no directory: %v, %v", got, err)
	}
}
