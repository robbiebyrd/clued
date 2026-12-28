package query_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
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

// A link of the user's own is made from what masking leaves of its address.
func TestLinksThatAreMasked(t *testing.T) {
	on := true
	cfg := session.Config{RedactAtCapture: &on, RedactPatterns: []string{"secret-plan", `HID-\d+`, `wiki\.acme\.com`}}
	inner := memsession.New()
	st, err := redact.FromConfig(inner, cfg)
	must(t, err)
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account}))
	svc := &query.Service{Store: st, AccountID: account}
	const address = "https://linear.app/acme/issue/ENG-42/secret-plan"
	got, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Add: []query.LinkRef{{Ref: address}}})
	if err != nil || len(got.Links) != 1 || got.Links[0].URL != "https://linear.app/acme/issue/ENG-42/[REDACTED:pattern-1]" || got.Links[0].Title != "" {
		t.Fatalf("links = %+v, %v", got, err)
	}
	const other = "https://runbooks.acme.com/secret-plan?a=b"
	got, err = svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Remove: []string{address}, Add: []query.LinkRef{{Ref: other, Title: "The secret-plan"}}})
	if err != nil || len(got.Links) != 1 || got.Links[0].URL != "https://runbooks.acme.com/[REDACTED:pattern-1]?a=b" || got.Links[0].Title != "The [REDACTED:pattern-1]" {
		t.Fatalf("links = %+v, %v", got, err)
	}
	d, err := inner.GetSession(ctx, account, "s1")
	must(t, err)
	if d.Map(session.UserLinksField)[got.Links[0].Key()] == nil {
		t.Errorf("the key is not that of the masked link: %v", d)
	}
	if got, err = svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Remove: []string{other}}); err != nil || len(got.Links) != 0 {
		t.Errorf("after the removal: %+v, %v", got, err)
	}
	for _, ref := range []string{"HID-12", "hid-12", "https://jira.acme.com/browse/HID-12", "https://wiki.acme.com/x"} {
		if got, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Add: []query.LinkRef{{Ref: ref}}}); err == nil {
			t.Errorf("%s is added: %+v", ref, got)
		}
	}
}

// A branch is stored as it is, and a ticket in it that masking hides is no link
// in any reader.
func TestLinksOfABranchThatMasksHide(t *testing.T) {
	const origin = "https://github.com/o/r"
	on := true
	masking := session.Config{RedactAtCapture: &on, RedactPatterns: []string{`HID-\d+`, `release/OPS-\d+`, `^ABC-1$`}}
	for _, c := range []struct {
		branch, off, on string
	}{
		{"feature/HID-12-rename", "HID-12", ""},
		{"feature/HID-12/ACME-1", "ACME-1 HID-12", "ACME-1"},
		{"release/OPS-3", "OPS-3", ""}, // by the text around it
		{"feature/OPS-3", "OPS-3", "OPS-3"},
		{"feature/ABC-1-x", "ABC-1", ""}, // by itself
	} {
		for want, cfg := range map[*string]session.Config{&c.off: {}, &c.on: masking} {
			inner := memsession.New()
			st, err := redact.FromConfig(inner, cfg, redact.Links(links.MaskStored))
			must(t, err)
			must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, LastSeen: time.Now()}))
			must(t, st.SetGitInfoIfMissing(ctx, account, "s1", origin, c.branch))
			d, err := inner.GetSession(ctx, account, "s1")
			must(t, err)
			if d["git_branch"] != c.branch {
				t.Errorf("%s is stored as %v", c.branch, d["git_branch"])
			}
			svc := &query.Service{Store: st, AccountID: account}
			check := func(reader string, found []links.Link, err error) {
				t.Helper()
				must(t, err)
				var ids []string
				for _, l := range found {
					ids = append(ids, l.ID)
				}
				if got := strings.Join(ids, " "); got != *want {
					t.Errorf("%s, masking %v, %s: links %q, want %q", c.branch, cfg.RedactsAtCapture(), reader, got, *want)
				}
			}
			of := func(d session.Doc) []links.Link { l, _ := d["links"].([]links.Link); return l }

			got, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1"})
			check("Links", got.Links, err)
			found, err := svc.FindSessions(ctx, query.FindSessionsArgs{})
			check("FindSessions", of(found[0]), err)
			if found[0]["git_branch"] != c.branch {
				t.Errorf("%s is found as %v", c.branch, found[0]["git_branch"])
			}
			about, err := svc.SessionContext(ctx, "s1")
			check("SessionContext", of(about.Session), err)
			full, err := svc.FullSession(ctx, "s1")
			check("FullSession", of(full), err)
			page, err := svc.FullPage(ctx, "s1", nil)
			check("FullPage", of(page.Session), err)
			work, err := svc.WorkLinks(ctx, query.WorkLinksArgs{GitOrigin: origin, Branch: c.branch})
			var ofWork []links.Link
			for _, l := range work {
				ofWork = append(ofWork, l.Link)
			}
			check("WorkLinks", ofWork, err)
			got, err = svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Add: []query.LinkRef{{Ref: "ZED-1"}}})
			must(t, err)
			for _, l := range got.Links {
				if l.ID != "ZED-1" && !strings.Contains(*want, l.ID) {
					t.Errorf("%s: %s is a link after a change", c.branch, l.ID)
				}
			}
		}
	}
}

// opaque is a store whose masking is not known, as a server can have for each
// account.
type opaque struct{ session.Store }

func TestLinksOfAStoreWithItsOwnMasking(t *testing.T) {
	masks, _ := redact.New([]string{"secret-plan", `HID-\d+`})
	st := opaque{redact.Wrap(memsession.New(), masks, nil, redact.Links(links.MaskStored))}
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account}))
	svc := &query.Service{Store: st, AccountID: account}
	if _, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Add: []query.LinkRef{{Ref: "HID-12"}}}); err == nil {
		t.Error("a link that the store dropped is no error")
	}
	got, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: "s1", Add: []query.LinkRef{{Ref: "https://www.figma.com/design/AbC/secret-plan"}}})
	if err != nil || len(got.Links) != 1 || got.Links[0].Title != "" {
		t.Errorf("links = %+v, %v", got, err)
	}
}

// A server can mask by account: every reader and every change of a session's
// links goes by the rules of the account whose session it is.
func TestLinksOfAStoreThatMasksByAccount(t *testing.T) {
	const origin, branch, plain = "https://github.com/o/r", "feature/HID-12-rename", "other"
	now := time.Now()
	setup := func(t *testing.T) (*sessiontest.MaskedByAccount, func(account string) *query.Service) {
		masks, errs := redact.New([]string{"secret-plan", `HID-\d+`})
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		st := &sessiontest.MaskedByAccount{Store: memsession.New(), Masks: map[string]*redact.Redactor{account: masks}}
		for _, acc := range []string{account, plain} {
			for _, id := range []string{"-1", "-2"} {
				must(t, st.UpsertSession(ctx, session.Session{SessionID: acc + id, AccountID: acc, GitOrigin: origin, GitBranch: branch, LastSeen: now}))
			}
		}
		return st, func(acc string) *query.Service {
			return &query.Service{Store: st, AccountID: acc, Now: func() time.Time { return now }}
		}
	}

	t.Run("the branch's ticket", func(t *testing.T) {
		st, of := setup(t)
		for acc, want := range map[string]string{account: "", plain: "HID-12"} {
			svc, id := of(acc), acc+"-1"
			check := func(reader string, found []links.Link, err error) {
				t.Helper()
				must(t, err)
				var ids []string
				for _, l := range found {
					ids = append(ids, l.ID)
				}
				if got := strings.Join(ids, " "); got != want {
					t.Errorf("%s of %s: links %q, want %q", reader, acc, got, want)
				}
				// A lookup of an account's rules may cost a server something.
				if st.Asked != 1 {
					t.Errorf("%s of %s asks for the masking %d times", reader, acc, st.Asked)
				}
				st.Asked = 0
			}
			in := func(d session.Doc) []links.Link { l, _ := d["links"].([]links.Link); return l }
			st.Asked = 0

			got, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: id})
			check("Links", got.Links, err)
			found, err := svc.FindSessions(ctx, query.FindSessionsArgs{})
			must(t, err)
			if len(found) != 2 {
				t.Fatalf("%s has %d sessions", acc, len(found))
			}
			check("FindSessions", in(found[0]), err)
			about, err := svc.SessionContext(ctx, id)
			check("SessionContext", in(about.Session), err)
			full, err := svc.FullSession(ctx, id)
			check("FullSession", in(full), err)
			page, err := svc.FullPage(ctx, id, nil)
			must(t, err)
			check("FullPage", in(page.Session), err)
			work, err := svc.WorkLinks(ctx, query.WorkLinksArgs{GitOrigin: origin, Branch: branch})
			var ofWork []links.Link
			for _, l := range work {
				ofWork = append(ofWork, l.Link)
			}
			check("WorkLinks", ofWork, err)
		}
	})

	// The clock stands still, so the first link has the time of the second.
	t.Run("a hidden link in the second of another", func(t *testing.T) {
		st, of := setup(t)
		id := account + "-1"
		add := func(refs ...string) error {
			args := query.SessionLinksArgs{SessionID: id}
			for _, ref := range refs {
				args.Add = append(args.Add, query.LinkRef{Ref: ref})
			}
			_, err := of(account).Links(ctx, args)
			return err
		}
		must(t, add("ACME-1"))
		for _, refs := range [][]string{{"HID-13"}, {"ACME-2", "HID-13"}} {
			if err := add(refs...); err == nil || !strings.Contains(err.Error(), "hides what names the link") {
				t.Errorf("adding %v: %v", refs, err)
			}
		}
		d, err := st.GetSession(ctx, account, id)
		must(t, err)
		if users := d.Map(session.UserLinksField); len(users) != 1 {
			t.Errorf("stored = %v", users)
		}
		if _, err := of(plain).Links(ctx, query.SessionLinksArgs{SessionID: plain + "-1", Add: []query.LinkRef{{Ref: "HID-13"}}}); err != nil {
			t.Errorf("an account without the rule: %v", err)
		}
	})

	const address = "https://linear.app/acme/issue/ENG-42/secret-plan"
	const design = "https://www.figma.com/design/AbC/secret-plan"
	for name, c := range map[string]struct{ add, shown, remove string }{
		"a design by the address shown":    {design, "https://www.figma.com/design/AbC/[REDACTED:pattern-1]", "https://www.figma.com/design/AbC/[REDACTED:pattern-1]"},
		"a design by its original address": {design, "https://www.figma.com/design/AbC/[REDACTED:pattern-1]", design},
		"a ticket by the address shown":    {address, "https://linear.app/acme/issue/ENG-42/[REDACTED:pattern-1]", "https://linear.app/acme/issue/ENG-42/[REDACTED:pattern-1]"},
		"a ticket by its original address": {address, "https://linear.app/acme/issue/ENG-42/[REDACTED:pattern-1]", address},
		"a page by the address shown":      {"https://runbooks.acme.com/secret-plan", "https://runbooks.acme.com/[REDACTED:pattern-1]", "https://runbooks.acme.com/[REDACTED:pattern-1]"},
		"a page by its original address":   {"https://runbooks.acme.com/secret-plan", "https://runbooks.acme.com/[REDACTED:pattern-1]", "https://runbooks.acme.com/secret-plan"},
	} {
		t.Run("removing "+name, func(t *testing.T) {
			_, of := setup(t)
			svc, id := of(account), account+"-1"
			has := func(got query.SessionLinks) bool {
				return slices.ContainsFunc(got.Links, func(l links.Link) bool { return l.URL == c.shown })
			}
			got, err := svc.Links(ctx, query.SessionLinksArgs{SessionID: id, Add: []query.LinkRef{{Ref: c.add}}})
			must(t, err)
			if !has(got) {
				t.Fatalf("links = %+v", got.Links)
			}
			if got, err = svc.Links(ctx, query.SessionLinksArgs{SessionID: id, Remove: []string{c.remove}}); err != nil || has(got) {
				t.Errorf("after the removal: %+v, %v", got.Links, err)
			}
		})
	}
}
