package sessionevents

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/collect/snapshot"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

func ctxEv(account, sessionID, cwd string, sections map[string]string) session.Doc {
	m := map[string]any{}
	for k, v := range sections {
		m[k] = v
	}
	d := session.Doc{"hook_event_name": snapshot.EventName, "cwd": cwd, "collected_at": t0.Format("2006-01-02T15:04:05.999999999Z07:00"), "sections": m}
	if account != "" {
		d["account_id"] = account
	}
	if sessionID != "" {
		d["session_id"] = sessionID
	}
	return d
}

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestInitialSnapshotAllSections(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, ctxEv(acct, sid, "/w", map[string]string{"BRANCH": "main", "LOG": "abc"}))
	got := r.rec.all()
	if len(got) != 1 || got[0].Type != typeContextChanged {
		t.Fatalf("events %v", r.rec.types())
	}
	d := data(t, got[0])
	if d["initial"] != true || fmt.Sprint(strs(d["changed"])) != "[BRANCH LOG]" || len(strs(d["removed"])) != 0 || d["session_id"] != sid || d["cwd"] != "/w" {
		t.Errorf("data %v", d)
	}
	if got[0].Subject != sid || got[0].Project != slug || got[0].Route.Account != acct {
		t.Errorf("route %+v subject %q", got[0].Route, got[0].Subject)
	}
	r.rec.validateAll(t)
}

func TestOnlyChangedSections(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, ctxEv(acct, sid, "/w", map[string]string{"BRANCH": "main", "LOG": "abc"}))
	r.hook(t, ctxEv(acct, sid, "/w", map[string]string{"BRANCH": "dev", "LOG": "abc"}))
	got := r.rec.all()
	if len(got) != 2 {
		t.Fatalf("events %v", r.rec.types())
	}
	d := data(t, got[1])
	secs := d["sections"].(map[string]any)
	if d["initial"] != false || fmt.Sprint(strs(d["changed"])) != "[BRANCH]" || len(secs) != 1 {
		t.Errorf("data %v", d)
	}
	if b := secs["BRANCH"].(map[string]any); b["body"] != "dev" || b["truncated"] != false {
		t.Errorf("section %v", b)
	}
	r.rec.validateAll(t)
}

func TestNoChangeNoEvent(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	for i := 0; i < 3; i++ {
		r.hook(t, ctxEv(acct, sid, "/w", map[string]string{"BRANCH": "main"}))
	}
	if n := len(r.rec.all()); n != 1 {
		t.Fatalf("%d events, want only the initial one", n)
	}
}

func TestRemovedSection(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, ctxEv(acct, sid, "/w", map[string]string{"BRANCH": "main", "PLANS": "p"}))
	r.hook(t, ctxEv(acct, sid, "/w", map[string]string{"BRANCH": "main"}))
	d := data(t, r.rec.all()[1])
	if fmt.Sprint(strs(d["removed"])) != "[PLANS]" || len(strs(d["changed"])) != 0 || len(d["sections"].(map[string]any)) != 0 {
		t.Errorf("data %v", d)
	}
	r.rec.validateAll(t)
}

func TestSectionCap(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, ctxEv(acct, sid, "/w", map[string]string{"BIG": strings.Repeat("x", 10<<10), "RUNES": strings.Repeat("é", 3000)}))
	secs := data(t, r.rec.all()[0])["sections"].(map[string]any)
	big := secs["BIG"].(map[string]any)
	if len(big["body"].(string)) != 4096 || big["truncated"] != true {
		t.Errorf("BIG len %d truncated %v", len(big["body"].(string)), big["truncated"])
	}
	ru := secs["RUNES"].(map[string]any)["body"].(string)
	if len(ru) > 4096 || !utf8.ValidString(ru) || ru != strings.Repeat("é", len(ru)/2) {
		t.Errorf("RUNES body split a rune (len %d)", len(ru))
	}
	r.rec.validateAll(t)
}

func TestNoSessionKeyedByCwd(t *testing.T) {
	r := newRig(t)
	r.hook(t, ctxEv(acct, "", "/w", map[string]string{"A": "1"}))
	r.hook(t, ctxEv(acct, "", "/w", map[string]string{"A": "1"}))
	r.hook(t, ctxEv(acct, "", "/other", map[string]string{"A": "1"}))
	got := r.rec.all()
	if len(got) != 2 {
		t.Fatalf("events %v", r.rec.types())
	}
	if got[0].Subject != "/w" || got[1].Subject != "/other" || got[0].Session != "" {
		t.Errorf("subjects %q %q session %q", got[0].Subject, got[1].Subject, got[0].Session)
	}
	if _, has := data(t, got[0])["session_id"]; has {
		t.Error("session_id set without a session")
	}
	r.rec.validateAll(t)
}

func TestContextNoAccountNoEvent(t *testing.T) {
	r := newRig(t)
	r.hook(t, ctxEv("", sid, "/w", map[string]string{"A": "1"}))
	if n := len(r.rec.all()); n != 0 {
		t.Fatalf("published without an account: %v", r.rec.types())
	}
}

func TestContextAccountsDoNotShareState(t *testing.T) {
	r := newRig(t)
	r.hook(t, ctxEv("a1", sid, "/w", map[string]string{"A": "1"}))
	r.hook(t, ctxEv("a2", sid, "/w", map[string]string{"A": "1"}))
	r.clk.Advance(defaultResolveWait) // both sessions are unknown: release them
	if n := len(r.rec.all()); n != 2 {
		t.Fatalf("%d events, want one initial per account", n)
	}
}

type failHook struct {
	session.Store
	fail bool
}

func (f *failHook) InsertHookEvent(c context.Context, ev session.Doc) error {
	if f.fail {
		return errors.New("boom")
	}
	return f.Store.InsertHookEvent(c, ev)
}

func TestFailedWriteDoesNotConsumeChange(t *testing.T) {
	r := newRig(t)
	fh := &failHook{Store: r.spy}
	r.st.Store = fh
	fh.fail = true
	if err := r.s.InsertHookEvent(ctx, ctxEv(acct, sid, "/w", map[string]string{"A": "1"})); err == nil {
		t.Fatal("want the inner error")
	}
	if n := len(r.rec.all()); n != 0 {
		t.Fatalf("published after a failed write: %v", r.rec.types())
	}
	fh.fail = false
	r.hook(t, ctxEv(acct, sid, "/w", map[string]string{"A": "1"}))
	r.clk.Advance(defaultResolveWait)
	if d := data(t, r.rec.all()[0]); d["initial"] != true {
		t.Errorf("the failed write consumed the initial snapshot: %v", d)
	}
}

func TestContextLRUBounded(t *testing.T) {
	c := newContextLRU(2)
	for _, k := range []string{"a", "b", "c"} {
		c.put(contextKey{"acc", k}, nil)
	}
	if _, ok := c.get(contextKey{"acc", "a"}); ok {
		t.Error("oldest entry kept past the bound")
	}
	if _, ok := c.get(contextKey{"acc", "c"}); !ok {
		t.Error("newest entry lost")
	}
}

// An initial snapshot over 16 KiB becomes a preview that keeps what changed
// and says where to read the rest, never a bare notice.
func TestOversizeContextIsPreview(t *testing.T) {
	for _, withSession := range []bool{true, false} {
		r := newRig(t)
		r.upsert(t, orig)
		sections := map[string]string{}
		for i := range 11 {
			sections[fmt.Sprintf("S%02d", i)] = strings.Repeat("y", 4<<10)
		}
		id := ""
		if withSession {
			id = sid
		}
		r.hook(t, ctxEv(acct, id, "/w", sections))
		got := r.rec.all()
		if len(got) != 1 {
			t.Fatalf("events %v", r.rec.types())
		}
		if got[0].Payload != events.TierPreview {
			t.Fatalf("tier %s, want preview", got[0].Payload)
		}
		d := data(t, got[0])
		if d["initial"] != true || len(strs(d["changed"])) != 11 || len(strs(d["removed"])) != 0 || d["cwd"] != "/w" {
			t.Errorf("preview %v", d)
		}
		f, _ := d["fetch"].(map[string]any)
		mcp, _ := f["mcp"].(map[string]any)
		args, _ := mcp["args"].(map[string]any)
		if withSession {
			if d["session_id"] != sid || mcp["tool"] != "get_session_context" || args["session_id"] != sid {
				t.Errorf("session preview %v", d)
			}
		} else if mcp["tool"] != "prime_context" || args["cwd"] != "/w" {
			t.Errorf("cwd preview %v", d)
		}
		if _, ok := d["sections"]; ok {
			t.Error("the preview carries the sections")
		}
		r.rec.validateAll(t)
	}
}
