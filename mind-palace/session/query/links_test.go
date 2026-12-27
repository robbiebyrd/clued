package query_test

import (
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

func TestLinksAddsAndRemoves(t *testing.T) {
	st := memsession.New()
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, GitBranch: "feature/ACME-1-x", LastSeen: time.Now()}))
	svc := &query.Service{Store: st, AccountID: account}

	got, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1"})
	if err != nil || len(got.Links) != 1 || got.Links[0].Source != links.SourceBranch {
		t.Fatalf("links = %+v, %v", got, err)
	}
	got, err = svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Remove: []string{"acme-1"}, Add: []query.LinkRef{{Ref: "o/r#7", Title: "Log in"}, {Ref: "https://wiki.acme.com/x", Kind: "document"}}})
	if err != nil || len(got.Links) != 2 || got.Links[0].Source != links.SourceUser {
		t.Fatalf("after the change: %+v, %v", got, err)
	}
	// One bad ref changes nothing.
	for _, args := range []query.SessionLinksArgs{
		{SessionID: "s1", Add: []query.LinkRef{{Ref: "ACME-9"}, {Ref: "some words"}}},
		{SessionID: "s1", Add: []query.LinkRef{{Ref: "ACME-9"}}, Remove: []string{"ACME-404"}},
		{SessionID: "missing", Add: []query.LinkRef{{Ref: "ACME-9"}}},
		{Add: []query.LinkRef{{Ref: "ACME-9"}}},
	} {
		if _, err := svc.Links(ctx, args); err == nil {
			t.Errorf("Links(%+v): no error", args)
		}
	}
	// The link is found by its address too, also one of the kind the user set.
	got, err = svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Remove: []string{"https://github.com/o/r/pull/7/files", "https://wiki.acme.com/x"}})
	if err != nil || len(got.Links) != 0 {
		t.Errorf("after the removals: %+v, %v", got, err)
	}
	// The other reads give the same list and not the stored fields.
	must(t, func() error {
		_, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Add: []query.LinkRef{{Ref: "ACME-9"}}})
		return err
	}())
	found, err := svc.FindSessions(ctx, query.FindSessionsArgs{})
	must(t, err)
	if l, _ := found[0]["links"].([]links.Link); len(l) != 1 || l[0].ID != "ACME-9" || found[0][session.UserLinksField] != nil {
		t.Errorf("found = %v", found[0])
	}
}

// Metadata-only capture stores no links, and says so.
func TestLinksOfMetadataOnlyCapture(t *testing.T) {
	off := false
	st, err := redact.FromConfig(memsession.New(), session.Config{CaptureContent: &off})
	must(t, err)
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, LastSeen: time.Now()}))
	_, err = (&query.Service{Store: st, AccountID: account}).Links(ctx, query.SessionLinksArgs{SessionID: "s1", Add: []query.LinkRef{{Ref: "ACME-9"}}})
	if err == nil || !strings.Contains(err.Error(), "not stored") {
		t.Errorf("err = %v", err)
	}
}

func TestWorkLinks(t *testing.T) {
	st := memsession.New()
	svc := &query.Service{Store: st, AccountID: account}
	const origin = "https://github.com/o/r"
	at := time.Now().Add(-time.Hour)
	for i, s := range []session.Session{
		{SessionID: "old", GitOrigin: origin, GitBranch: "feat", Cwd: "/w1", LastSeen: at.Add(-60 * 24 * time.Hour)},
		{SessionID: "one", GitOrigin: origin, GitBranch: "feat", Cwd: "/w1", LastSeen: at},
		{SessionID: "two", GitOrigin: origin, GitBranch: "feat", Cwd: "/w2", LastSeen: at.Add(time.Minute)},
		{SessionID: "main", GitOrigin: origin, GitBranch: "main", Cwd: "/w1", LastSeen: at.Add(2 * time.Minute)},
		{SessionID: "fork", GitOrigin: origin + "-fork", GitBranch: "feat", Cwd: "/w3", LastSeen: at.Add(3 * time.Minute)},
	} {
		s.AccountID = account
		must(t, st.UpsertSession(ctx, s))
		must(t, st.SetSessionMeta(ctx, account, s.SessionID, links.Fields([]links.Link{
			{Kind: links.KindTicket, ID: "SHARED-1", Source: links.SourcePrompt},
			{Kind: links.KindTicket, ID: strings.ToUpper(s.SessionID) + "-1", Source: links.SourcePrompt},
		}, at.Add(time.Duration(i)*time.Second))))
	}
	ids := func(args query.WorkLinksArgs) string {
		t.Helper()
		got, err := svc.WorkLinks(ctx, args)
		must(t, err)
		var out []string
		for _, l := range got {
			out = append(out, l.ID+"@"+l.SessionID)
		}
		return strings.Join(out, " ")
	}
	branch := query.WorkLinksArgs{GitOrigin: origin, Branch: "feat", Dir: "/w1", Self: "two"}
	if got := ids(branch); got != "SHARED-1@two TWO-1@two ONE-1@one" {
		t.Errorf("the branch's = %s", got)
	}
	// The current session counts although it started on another branch.
	branch.Self = "main"
	if got := ids(branch); !strings.Contains(got, "MAIN-1@main") || !strings.Contains(got, "ONE-1@one") {
		t.Errorf("with the current session = %s", got)
	}
	if got := ids(query.WorkLinksArgs{Dir: "/w1", Self: "main"}); got != "MAIN-1@main SHARED-1@main ONE-1@one" {
		t.Errorf("the directory's = %s", got)
	}
	if got := ids(query.WorkLinksArgs{Dir: "/w1", Self: "unknown"}); got != "MAIN-1@main SHARED-1@main" {
		t.Errorf("of an unknown session = %s", got)
	}
	// What the user takes off one session is off the branch.
	_, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: "one", Remove: []string{"SHARED-1"}, Add: []query.LinkRef{{Ref: "MINE-1"}}})
	must(t, err)
	branch.Self = "two"
	if got := ids(branch); got != "MINE-1@one TWO-1@two ONE-1@one" {
		t.Errorf("after a removal = %s", got)
	}
}
