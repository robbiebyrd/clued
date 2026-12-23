package sessionevents

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// Close publishes the events a session holds while its lookup is in flight,
// in order and before the session's pending transcript batch.
func TestCloseFlushesHeldEventsBeforeTranscripts(t *testing.T) {
	r := newRig(t)
	r.spy.block = make(chan struct{})
	r.spy.entered = make(chan struct{}, 1)
	r.hook(t, stateEv(acct, "", "working", t0)) // started + state_changed, held
	<-r.spy.entered                             // the lookup is in flight
	r.lines(t, tline(0, "last words"))          // a pending batch of the same session
	if n := len(r.rec.all()); n != 0 {
		t.Fatalf("published %d before Close", n)
	}
	if err := r.s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"session.started", "session.state_changed", "transcript.lines_appended"}
	if fmt.Sprint(r.rec.types()) != fmt.Sprint(want) {
		t.Fatalf("types %v, want %v", r.rec.types(), want)
	}
	for _, e := range r.rec.all() {
		if e.Route.Account != acct || e.Project != "" {
			t.Errorf("account %q project %q", e.Route.Account, e.Project)
		}
	}
	if len(r.st.fifos) != 0 {
		t.Errorf("%d FIFOs left", len(r.st.fifos))
	}
	r.rec.validateAll(t)
}

// A held session whose slug is cached by the time Close runs goes out with
// it; an event published after Close goes out at once.
func TestCloseUsesCachedSlugAndHoldsNothingAfter(t *testing.T) {
	r := newRig(t)
	r.hook(t, stateEv(acct, "a", "b", t0))
	r.st.lookups.Wait()
	r.st.mu.Lock()
	r.st.cache.put(acct, sid, slug)
	r.st.mu.Unlock()
	if err := r.s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	got := r.rec.all()
	if len(got) != 1 || got[0].Project != slug {
		t.Fatalf("got %v", r.rec.types())
	}
	r.st.publish(acct, "late", "cloud.clued.session.updated", t0, map[string]any{"fields": map[string]any{"x": 1}})
	if n := len(r.rec.all()); n != 2 || len(r.st.fifos) != 0 {
		t.Errorf("after Close: %d events, %d FIFOs", n, len(r.st.fifos))
	}
}

// Writes marked as a replay (backfill) publish nothing; the same writes
// unmarked still do.
func TestReplayPublishesNothing(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	rctx := session.WithReplay(ctx)
	write := func(c context.Context) {
		t.Helper()
		if err := r.s.UpsertTranscriptLines(c, []session.TranscriptLine{tline(0, "hello")}); err != nil {
			t.Fatal(err)
		}
		if err := r.s.SetSessionMeta(c, acct, sid, session.Doc{"title": "t"}); err != nil {
			t.Fatal(err)
		}
		if err := r.s.InsertHookEvent(c, session.Doc{
			"hook_event_name": session.ModelChangedEventName, "session_id": sid, "account_id": acct, "to": "m", "at": t0,
		}); err != nil {
			t.Fatal(err)
		}
		if err := r.s.InsertHookEvent(c, hookEv("PreToolUse", nil)); err != nil {
			t.Fatal(err)
		}
		if err := r.s.UpsertSubagentLine(c, session.SubagentLine{AccountID: acct, SessionID: sid, SubagentID: "a", Seq: 1, Line: map[string]any{}}); err != nil {
			t.Fatal(err)
		}
		r.clk.Advance(time.Second)
	}
	write(rctx)
	if got := r.rec.types(); len(got) != 0 {
		t.Fatalf("a replay published %v", got)
	}
	write(ctx)
	seen := map[string]bool{}
	for _, ty := range r.rec.types() {
		seen[ty] = true
	}
	for _, ty := range []string{"transcript.lines_appended", "session.updated", "session.model_changed", "hook.pre_tool_use", "transcript.subagent_lines_appended"} {
		if !seen[ty] {
			t.Errorf("the live write did not publish %s (got %v)", ty, r.rec.types())
		}
	}
}

// A session with no project (a non-git cwd) is looked up once: after its
// first window expired, its next events go out at once with no GetSession,
// until the negative entry's TTL passes.
func TestNoProjectSessionCachedAsMiss(t *testing.T) {
	r := newRig(t)
	now := t0
	r.st.opts.Now = func() time.Time { return now }
	r.upsert(t, "") // the session exists, no origin
	r.hook(t, stateEv(acct, "a", "b", t0))
	r.st.lookups.Wait()
	r.clk.Advance(retryAfter)
	r.st.lookups.Wait()
	r.clk.Advance(defaultResolveWait)
	if n := len(r.rec.all()); n != 1 {
		t.Fatalf("first window published %d", n)
	}
	gets := r.spy.gets.Load()
	r.hook(t, stateEv(acct, "b", "c", t0))
	if n := len(r.rec.all()); n != 2 {
		t.Fatalf("the second window was held: %d events", n)
	}
	r.st.lookups.Wait()
	if r.spy.gets.Load() != gets || len(r.st.fifos) != 0 {
		t.Errorf("the second window looked up again (%d -> %d) or held (%d FIFOs)", gets, r.spy.gets.Load(), len(r.st.fifos))
	}
	if e := r.rec.all()[1]; e.Project != "" {
		t.Errorf("project %q", e.Project)
	}
	// Past the TTL the session is looked up again.
	now = now.Add(negativeTTL + time.Second)
	r.hook(t, stateEv(acct, "c", "d", t0))
	r.st.lookups.Wait()
	if r.spy.gets.Load() == gets {
		t.Error("no lookup after the TTL")
	}
}

// An upsert with a project overwrites the negative entry.
func TestUpsertWithProjectBeatsMiss(t *testing.T) {
	r := newRig(t)
	r.upsert(t, "")
	r.hook(t, stateEv(acct, "a", "b", t0))
	r.st.lookups.Wait()
	r.clk.Advance(retryAfter)
	r.st.lookups.Wait()
	r.clk.Advance(defaultResolveWait)
	r.upsert(t, orig)
	r.hook(t, stateEv(acct, "b", "c", t0))
	got := r.rec.all()
	if len(got) != 2 || got[1].Project != slug {
		t.Fatalf("got %d events, last project %q", len(got), got[len(got)-1].Project)
	}
}

// SetGitInfoIfMissing clears the negative entry: the next event is held and
// looked up, and takes the slug.
func TestGitInfoClearsMiss(t *testing.T) {
	r := newRig(t)
	r.upsert(t, "")
	r.hook(t, stateEv(acct, "a", "b", t0))
	r.st.lookups.Wait()
	r.clk.Advance(retryAfter)
	r.st.lookups.Wait()
	r.clk.Advance(defaultResolveWait)
	if err := r.s.SetGitInfoIfMissing(ctx, acct, sid, orig, "main"); err != nil {
		t.Fatal(err)
	}
	r.hook(t, stateEv(acct, "b", "c", t0))
	r.st.lookups.Wait()
	got := r.rec.all()
	if len(got) != 2 || got[1].Project != slug {
		t.Fatalf("got %d events, last project %q", len(got), got[len(got)-1].Project)
	}
}

// A meta write with no fields publishes nothing.
func TestEmptyMetaPublishesNothing(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	if err := r.s.SetSessionMeta(ctx, acct, sid, session.Doc{}); err != nil {
		t.Fatal(err)
	}
	if got := r.rec.types(); len(got) != 0 {
		t.Fatalf("published %v", got)
	}
}

// Held events count their encoded bytes: past the budget, the session's
// FIFO goes out at account scope and the event with it, in order.
func TestHeldBytesBounded(t *testing.T) {
	r := newRig(t)
	big := strings.Repeat("x", 12<<10)
	n := 0
	for r.st.heldBytes+16<<10 <= maxHeldBytes && n < maxHeldBytes/(12<<10) {
		r.st.publish(acct, fmt.Sprint("s", n), "cloud.clued.session.updated", t0, map[string]any{"fields": map[string]any{"v": big}})
		n++
	}
	r.st.lookups.Wait()
	if len(r.rec.all()) != 0 {
		t.Fatalf("published %d under the budget", len(r.rec.all()))
	}
	r.st.publish(acct, "s0", "cloud.clued.session.updated", t0, map[string]any{"fields": map[string]any{"v": big}})
	r.st.publish(acct, "s0", "cloud.clued.session.updated", t0, map[string]any{"fields": map[string]any{"v": big}})
	got := r.rec.all()
	if len(got) < 2 {
		t.Fatalf("over the budget published %d", len(got))
	}
	for _, e := range got {
		if e.Project != "" || e.Route.Account != acct || e.Subject != "s0" {
			t.Errorf("event %s subject %q project %q", events.Short(e.Type), e.Subject, e.Project)
		}
	}
	if r.st.heldBytes > maxHeldBytes {
		t.Errorf("held %d bytes, cap %d", r.st.heldBytes, maxHeldBytes)
	}
}

// The replay mark spares only the idempotent writes backfill makes: a
// delete and a live state change publish whatever the mark says.
func TestReplayNeverHidesDeletesOrStateChanges(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	rctx := session.WithReplay(ctx)
	if err := r.s.InsertHookEvent(rctx, stateEv(acct, "", "working", t0)); err != nil {
		t.Fatal(err)
	}
	if err := r.s.InsertHookEvent(rctx, memEv("memory-note", "x", nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.DeleteMemory(rctx, session.MemoryDelete{AccountID: acct, Hashes: []string{"h-memory-note"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.DeleteSessions(rctx, session.ForgetQuery{AccountID: acct, SessionIDs: []string{sid}}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, ty := range r.rec.types() {
		seen[ty] = true
	}
	for _, ty := range []string{"session.started", "session.state_changed", "memory.forgotten", "session.deleted"} {
		if !seen[ty] {
			t.Errorf("a replay-marked %s was hidden (got %v)", ty, r.rec.types())
		}
	}
	if seen["memory.saved"] {
		t.Error("a replayed memory insert published")
	}
}
