package sessionevents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/livestate"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
)

const (
	acct = "acc"
	sid  = "11111111-2222-3333-4444-555555555555"
	slug = "github.com__owner__repo"
	orig = "https://github.com/owner/repo.git"
)

// recorder is a Publisher that stamps what the hub would, so every event
// it sees can be validated against the schemas.
type recorder struct {
	mu  sync.Mutex
	got []events.CloudEvent
}

func (r *recorder) Publish(e events.CloudEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e.Seq = int64(len(r.got) + 1)
	e.Epoch = "test"
	e.ID = fmt.Sprintf("test-%d", e.Seq)
	r.got = append(r.got, e)
}

func (r *recorder) all() []events.CloudEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]events.CloudEvent(nil), r.got...)
}

// types lists the short event types published so far.
func (r *recorder) types() []string {
	var out []string
	for _, e := range r.all() {
		out = append(out, events.Short(e.Type))
	}
	return out
}

func (r *recorder) validateAll(t *testing.T) {
	t.Helper()
	for _, e := range r.all() {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if err := events.ValidateEvent(raw); err != nil {
			t.Errorf("%s: %v\n%s", e.Type, err, raw)
		}
	}
}

func data(t *testing.T, e events.CloudEvent) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.Data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// clock is a manual timer source: Advance runs the due callbacks.
type clock struct {
	mu     sync.Mutex
	now    time.Duration
	timers []*fakeTimer
}

type fakeTimer struct {
	at      time.Duration
	f       func()
	stopped bool
	fired   bool
}

func (c *clock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	tm := &fakeTimer{at: c.now + d, f: f}
	c.timers = append(c.timers, tm)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := !tm.stopped && !tm.fired
		tm.stopped = true
		return was
	}
}

func (c *clock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, tm := range c.timers {
		if !tm.stopped && !tm.fired {
			n++
		}
	}
	return n
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now += d
	var due []*fakeTimer
	for _, tm := range c.timers {
		if !tm.stopped && !tm.fired && tm.at <= c.now {
			tm.fired = true
			due = append(due, tm)
		}
	}
	c.mu.Unlock()
	for _, tm := range due {
		tm.f()
	}
}

// spy counts GetSession calls and can block them.
type spy struct {
	session.Store
	gets    atomic.Int32
	block   chan struct{}
	entered chan struct{}
}

func (s *spy) GetSession(c context.Context, account, id string) (session.Doc, error) {
	s.gets.Add(1)
	if s.entered != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
	}
	if s.block != nil {
		select {
		case <-s.block:
		case <-c.Done():
			return nil, c.Err()
		}
	}
	return s.Store.GetSession(c, account, id)
}

type rig struct {
	rec *recorder
	clk *clock
	spy *spy
	st  *store
	s   session.Store
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{rec: &recorder{}, clk: &clock{}, spy: &spy{Store: memsession.New()}}
	r.s = Wrap(r.spy, r.rec, Options{Now: func() time.Time { return t0 }, AfterFunc: r.clk.AfterFunc, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	r.st = r.s.(*store)
	t.Cleanup(func() { _ = r.s.Close(ctx) })
	return r
}

func (r *rig) upsert(t *testing.T, origin string) {
	t.Helper()
	if err := r.s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: acct, GitOrigin: origin, LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) hook(t *testing.T, ev session.Doc) {
	t.Helper()
	if err := r.s.InsertHookEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
}

func stateEv(account, from, to string, at time.Time) session.Doc {
	d := session.Doc{
		"hook_event_name": session.StateChangedEventName, "session_id": sid,
		"from": from, "to": to, "reason": "Stop", "at": at,
	}
	if account != "" {
		d["account_id"] = account
	}
	return d
}

func TestWrapPassesConformance(t *testing.T) {
	hub := events.NewHub(events.HubOptions{})
	sessiontest.Run(t, func(*testing.T) session.Store {
		return Wrap(memsession.New(), hub, Options{})
	})
}

func TestNilPublisherReturnsInner(t *testing.T) {
	in := memsession.New()
	if Wrap(in, nil, Options{}) != session.Store(in) {
		t.Fatal("a nil publisher must not wrap")
	}
}

func TestStartedThenStateChanged(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	for _, st := range []string{"working", "working", "waiting"} {
		if _, err := livestate.Observe(ctx, r.s, acct, sid, st, "Stop", t0); err != nil {
			t.Fatal(err)
		}
	}
	got := r.rec.all()
	want := []string{"session.started", "session.state_changed", "session.state_changed"}
	if fmt.Sprint(r.rec.types()) != fmt.Sprint(want) {
		t.Fatalf("types %v, want %v", r.rec.types(), want)
	}
	if d := data(t, got[0]); d["state"] != "working" || d["at"] == "" {
		t.Errorf("started data %v", d)
	}
	if d := data(t, got[1]); d["from"] != "" || d["to"] != "working" || d["reason"] != "Stop" {
		t.Errorf("first change %v", d)
	}
	if d := data(t, got[2]); d["from"] != "working" || d["to"] != "waiting" {
		t.Errorf("second change %v", d)
	}
	for _, e := range got {
		if e.Route.Account != acct || e.Route.Project != slug || e.Project != slug || e.Session != sid || e.Subject != sid {
			t.Errorf("route %+v project %q session %q subject %q", e.Route, e.Project, e.Session, e.Subject)
		}
	}
	r.rec.validateAll(t)
}

// A live-state write older than the one the store took is stale: the
// stored state stays and nothing is published for it.
func TestStaleStateWritePublishesNothing(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	changed, err := livestate.Observe(ctx, r.s, acct, sid, "waiting", "PermissionRequest", t0.Add(2*time.Second))
	if err != nil || !changed {
		t.Fatalf("newer write: changed %v, err %v", changed, err)
	}
	changed, err = livestate.Observe(ctx, r.s, acct, sid, "working", "PreToolUse", t0.Add(time.Second))
	if err != nil || changed {
		t.Fatalf("stale write: changed %v, err %v; want false, nil", changed, err)
	}
	want := []string{"session.started", "session.state_changed"}
	if fmt.Sprint(r.rec.types()) != fmt.Sprint(want) {
		t.Fatalf("types %v, want %v", r.rec.types(), want)
	}
	if d := data(t, r.rec.all()[1]); d["from"] != "" || d["to"] != "waiting" {
		t.Errorf("change %v, want >waiting", d)
	}
	doc, err := r.s.GetSession(ctx, acct, sid)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := doc.String("live_state"); got != "waiting" {
		t.Errorf("live_state = %q, want waiting", got)
	}
	r.rec.validateAll(t)
}

func TestNoEventOnInnerError(t *testing.T) {
	r := newRig(t)
	if _, err := livestate.Observe(ctx, r.s, acct, "unknown", "working", "Stop", t0); err == nil {
		t.Fatal("want ErrNotFound")
	}
	if err := r.s.SetSessionMeta(ctx, acct, "unknown", session.Doc{"title": "x"}); err == nil {
		t.Fatal("want ErrNotFound")
	}
	if got := r.rec.all(); len(got) != 0 {
		t.Fatalf("events after errors: %v", r.rec.types())
	}
	if r.clk.pending() != 0 {
		t.Error("an error left a timer")
	}
}

func TestNoAccountNoEvent(t *testing.T) {
	r := newRig(t)
	r.upsert(t, "")
	if err := r.s.SetGitInfoIfMissing(ctx, acct, sid, orig, "main"); err != nil {
		t.Fatal(err)
	}
	r.hook(t, stateEv("", "", "working", t0))
	r.hook(t, session.Doc{"hook_event_name": session.ModelChangedEventName, "session_id": sid, "to": "m", "at": t0})
	_ = r.s.SetSessionMeta(ctx, "", sid, session.Doc{"title": "x"}) // the store may refuse it; either way no event
	_, _ = r.s.DeleteSessions(ctx, session.ForgetQuery{SessionIDs: []string{sid}})
	if got := r.rec.all(); len(got) != 0 {
		t.Fatalf("published without an account: %v", r.rec.types())
	}
	if r.clk.pending() != 0 || r.spy.gets.Load() != 0 {
		t.Error("an accountless write started a wait or a lookup")
	}
}

func TestProjectFromUpsertNoLookup(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	for i := 0; i < 5; i++ {
		r.hook(t, stateEv(acct, fmt.Sprint("s", i), fmt.Sprint("s", i+1), t0))
	}
	if n := r.spy.gets.Load(); n != 0 {
		t.Errorf("GetSession called %d times", n)
	}
	got := r.rec.all()
	if len(got) != 5 {
		t.Fatalf("%d events", len(got))
	}
	for _, e := range got {
		if e.Project != slug {
			t.Errorf("cluedproject %q", e.Project)
		}
	}
}

// SetGitInfoIfMissing caches nothing and publishes nothing; it wakes the
// waiting FIFOs, whose own account-scoped lookup then confirms the slug.
func TestGitInfoWakesLookupsOnly(t *testing.T) {
	r := newRig(t)
	r.upsert(t, "")
	r.hook(t, stateEv(acct, "a", "b", t0)) // no slug yet: held, one lookup
	r.st.lookups.Wait()
	if n := r.spy.gets.Load(); n != 1 {
		t.Fatalf("lookups %d, want 1", n)
	}
	if err := r.s.SetGitInfoIfMissing(ctx, acct, sid, orig, "main"); err != nil {
		t.Fatal(err)
	}
	r.st.lookups.Wait()
	got := r.rec.all()
	if len(got) != 1 || got[0].Project != slug || got[0].Route.Account != acct {
		t.Fatalf("got %v", r.rec.types())
	}
	if n := r.spy.gets.Load(); n != 2 {
		t.Errorf("lookups %d, want 2", n)
	}
}

// An upsert that stores only a missing session caches no project: the store can
// have kept another record. It wakes the lookup, as git info does.
func TestUpsertIfMissingCachesNoProject(t *testing.T) {
	r := newRig(t)
	late := session.Session{SessionID: sid, AccountID: acct, GitOrigin: "https://github.com/other/repo", LastSeen: t0, IfMissing: true}
	r.upsert(t, orig)
	if err := r.s.UpsertSession(ctx, late); err != nil {
		t.Fatal(err)
	}
	r.hook(t, stateEv(acct, "a", "b", t0))
	r.st.lookups.Wait()
	if got := r.rec.all(); len(got) != 1 || got[0].Project != slug {
		t.Fatalf("got %v, want one event in the stored project", got)
	}

	r = newRig(t)
	r.hook(t, stateEv(acct, "a", "b", t0)) // no record yet: held
	r.st.lookups.Wait()
	late.GitOrigin = orig
	if err := r.s.UpsertSession(ctx, late); err != nil {
		t.Fatal(err)
	}
	r.st.lookups.Wait()
	if got := r.rec.all(); len(got) != 1 || got[0].Project != slug {
		t.Fatalf("got %v, want the held event in the project", got)
	}
}

// Two accounts on one session id: A's git origin never labels B's events.
func TestGitInfoNeverLabelsAnotherAccount(t *testing.T) {
	r := newRig(t)
	r.upsert(t, "") // account acc owns the session, no origin yet
	r.hook(t, stateEv("other", "", "working", t0))
	r.hook(t, stateEv(acct, "", "working", t0))
	r.st.lookups.Wait()
	if err := r.s.SetGitInfoIfMissing(ctx, acct, sid, orig, "main"); err != nil {
		t.Fatal(err)
	}
	r.st.lookups.Wait()
	r.clk.Advance(defaultResolveWait)
	r.st.lookups.Wait()
	var mine, theirs int
	for _, e := range r.rec.all() {
		switch e.Route.Account {
		case acct:
			mine++
			if e.Project != slug {
				t.Errorf("A's event project %q, want %q", e.Project, slug)
			}
		case "other":
			theirs++
			if e.Project != "" || e.Source != "/accounts/self" {
				t.Errorf("B's event carries project %q source %q", e.Project, e.Source)
			}
		}
	}
	if mine != 2 || theirs != 2 {
		t.Errorf("A published %d, B published %d, want 2 each", mine, theirs)
	}
	// B's later events still never take A's slug.
	r.hook(t, stateEv("other", "working", "waiting", t0))
	r.clk.Advance(defaultResolveWait)
	for _, e := range r.rec.all() {
		if e.Route.Account == "other" && e.Project != "" {
			t.Errorf("B's event carries project %q", e.Project)
		}
	}
}

func TestPendingSessionsAreBounded(t *testing.T) {
	r := newRig(t)
	for i := 0; i < maxFIFOs; i++ {
		if err := r.st.Store.UpsertSession(ctx, session.Session{SessionID: fmt.Sprint("s", i), AccountID: acct, LastSeen: t0}); err != nil {
			t.Fatal(err)
		}
		r.st.publish(acct, fmt.Sprint("s", i), "cloud.clued.session.updated", t0, map[string]any{"fields": map[string]any{}})
	}
	r.st.lookups.Wait()
	if len(r.rec.all()) != 0 || len(r.st.fifos) != maxFIFOs {
		t.Fatalf("published %d, pending %d", len(r.rec.all()), len(r.st.fifos))
	}
	gets := r.spy.gets.Load()
	r.st.publish(acct, "overflow", "cloud.clued.session.updated", t0, map[string]any{"fields": map[string]any{}})
	got := r.rec.all()
	if len(got) != 1 || got[0].Project != "" || got[0].Route.Account != acct {
		t.Fatalf("overflow event: %v", got)
	}
	r.st.lookups.Wait()
	if r.spy.gets.Load() != gets || len(r.st.fifos) != maxFIFOs {
		t.Error("the overflow started a lookup or a FIFO")
	}
}

func TestOverflowKeepsStartedAndCountsDrops(t *testing.T) {
	r := newRig(t)
	r.hook(t, stateEv(acct, "", "working", t0)) // started + state_changed
	for i := 0; i < maxHeld+5; i++ {
		r.hook(t, stateEv(acct, fmt.Sprint("s", i), fmt.Sprint("s", i+1), t0))
	}
	r.st.lookups.Wait()
	if n := r.st.dropped.Load(); n != 7 {
		t.Errorf("dropped %d, want 7", n)
	}
	r.upsert(t, orig)
	got := r.rec.all()
	if len(got) != maxHeld || events.Short(got[0].Type) != "session.started" {
		t.Fatalf("%d events, first %s", len(got), got[0].Type)
	}
}

func TestEventBeforeSessionWaitsForSlug(t *testing.T) {
	r := newRig(t)
	r.hook(t, stateEv(acct, "", "working", t0)) // session unknown: held
	r.st.lookups.Wait()
	if n := r.spy.gets.Load(); n != 1 {
		t.Fatalf("lookups %d, want 1", n)
	}
	r.hook(t, stateEv(acct, "working", "waiting", t0))
	if got := r.rec.all(); len(got) != 0 {
		t.Fatalf("published before the slug: %v", r.rec.types())
	}
	r.upsert(t, orig)
	want := []string{"session.started", "session.state_changed", "session.state_changed"}
	if fmt.Sprint(r.rec.types()) != fmt.Sprint(want) {
		t.Fatalf("types %v, want %v", r.rec.types(), want)
	}
	for _, e := range r.rec.all() {
		if e.Project != slug {
			t.Errorf("project %q", e.Project)
		}
	}
	r.hook(t, stateEv(acct, "waiting", "working", t0)) // after: in order, direct
	if n := len(r.rec.all()); n != 4 {
		t.Fatalf("%d events", n)
	}
	if r.clk.pending() != 0 {
		t.Error("timers left after the flush")
	}
	if n := r.spy.gets.Load(); n != 1 {
		t.Errorf("lookups %d, want 1 (the retry was cancelled)", n)
	}
	r.rec.validateAll(t)
}

func TestLookupRetriesOnceThenResolves(t *testing.T) {
	r := newRig(t)
	r.hook(t, stateEv(acct, "a", "b", t0))
	r.st.lookups.Wait()
	// The session appears in the inner store only, with no Upsert through
	// the decorator: the retry finds it.
	if err := r.spy.Store.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: acct, GitOrigin: orig, LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	r.clk.Advance(retryAfter)
	r.st.lookups.Wait()
	got := r.rec.all()
	if len(got) != 1 || got[0].Project != slug {
		t.Fatalf("got %v", r.rec.types())
	}
	if n := r.spy.gets.Load(); n != 2 {
		t.Errorf("lookups %d, want 2", n)
	}
}

func TestUnresolvedPublishesAfterWait(t *testing.T) {
	r := newRig(t)
	r.hook(t, stateEv(acct, "", "working", t0))
	r.st.lookups.Wait()
	r.clk.Advance(retryAfter)
	r.st.lookups.Wait()
	r.clk.Advance(defaultResolveWait - retryAfter - time.Millisecond)
	if n := len(r.rec.all()); n != 0 {
		t.Fatalf("published %d events before ResolveWait", n)
	}
	r.clk.Advance(time.Millisecond)
	got := r.rec.all()
	if len(got) != 2 {
		t.Fatalf("got %v", r.rec.types())
	}
	for _, e := range got {
		if e.Project != "" || e.Route.Account != acct {
			t.Errorf("project %q account %q", e.Project, e.Route.Account)
		}
		raw, _ := json.Marshal(e)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		if _, ok := m["cluedproject"]; ok {
			t.Error("cluedproject present on an unresolved event")
		}
	}
	if n := r.spy.gets.Load(); n != 2 {
		t.Errorf("lookups %d, want 2 (one try and one retry)", n)
	}
	if len(r.st.fifos) != 0 || r.clk.pending() != 0 {
		t.Errorf("fifos %d timers %d left", len(r.st.fifos), r.clk.pending())
	}
	r.rec.validateAll(t)
}

func TestHeldEventsAreBounded(t *testing.T) {
	r := newRig(t)
	for i := 0; i < maxHeld+10; i++ {
		r.hook(t, stateEv(acct, fmt.Sprint("s", i), fmt.Sprint("s", i+1), t0))
	}
	r.st.lookups.Wait()
	r.upsert(t, orig)
	got := r.rec.all()
	if len(got) != maxHeld {
		t.Fatalf("%d events, want %d", len(got), maxHeld)
	}
	if d := data(t, got[0]); d["from"] != "s10" {
		t.Errorf("oldest kept %v, want s10 (the first 10 dropped)", d["from"])
	}
}

func TestWriteNotDelayedByLookup(t *testing.T) {
	r := newRig(t)
	r.spy.block = make(chan struct{})
	r.spy.entered = make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() { done <- r.s.InsertHookEvent(ctx, stateEv(acct, "", "working", t0)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the write waited for GetSession")
	}
	<-r.spy.entered // the lookup is running and blocked
	if n := len(r.rec.all()); n != 0 {
		t.Fatalf("%d events before the lookup", n)
	}
	// Close cancels the blocked lookup, so no goroutine is left.
	if err := r.s.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestMetaPublishesUpdated(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	if err := r.s.SetSessionMeta(ctx, acct, sid, session.Doc{"title": "Fix the build"}); err != nil {
		t.Fatal(err)
	}
	got := r.rec.all()
	if len(got) != 1 || events.Short(got[0].Type) != "session.updated" {
		t.Fatalf("got %v", r.rec.types())
	}
	f, _ := data(t, got[0])["fields"].(map[string]any)
	if f["title"] != "Fix the build" {
		t.Errorf("fields %v", f)
	}
	r.rec.validateAll(t)
}

func TestModelChanged(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, session.Doc{
		"hook_event_name": session.ModelChangedEventName, "session_id": sid, "account_id": acct,
		"from": "m1", "to": "m2", "at": t0.Format(time.RFC3339Nano), "source": "limits",
	})
	got := r.rec.all()
	if len(got) != 1 || events.Short(got[0].Type) != "session.model_changed" {
		t.Fatalf("got %v", r.rec.types())
	}
	d := data(t, got[0])
	if d["from"] != "m1" || d["to"] != "m2" || d["at"] != t0.Format(time.RFC3339Nano) {
		t.Errorf("data %v", d)
	}
	r.rec.validateAll(t)
}

// Hook events other than the session lifecycle ones publish no session.*
// event: each belongs to its own topic (hook, limits, ...).
func TestOtherHookEventsPublishNoSessionEvents(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	for _, name := range []string{"PreToolUse", session.LimitsEventName} {
		r.hook(t, session.Doc{"hook_event_name": name, "session_id": sid, "account_id": acct})
	}
	for _, e := range r.rec.all() {
		if strings.HasPrefix(e.Type, "cloud.clued.session.") {
			t.Errorf("published %s", e.Type)
		}
	}
}

func TestDeleteSessionsPublishesDeleted(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	out, err := r.s.DeleteSessions(ctx, session.ForgetQuery{AccountID: acct, SessionIDs: []string{sid, "orphan"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Sessions) != 2 {
		t.Fatalf("forgotten %v", out.Sessions)
	}
	got := r.rec.all()
	if len(got) != 2 {
		t.Fatalf("got %v", r.rec.types())
	}
	byID := map[string]events.CloudEvent{}
	for _, e := range got {
		if events.Short(e.Type) != "session.deleted" || e.Route.Account != acct {
			t.Errorf("event %s account %q", e.Type, e.Route.Account)
		}
		byID[e.Subject] = e
	}
	if byID[sid].Project != slug {
		t.Errorf("project of the known session %q", byID[sid].Project)
	}
	if byID["orphan"].Project != "" {
		t.Errorf("project of the unknown session %q", byID["orphan"].Project)
	}
	r.rec.validateAll(t)
	// The cache forgot the session: its next event has to look it up.
	r.hook(t, stateEv(acct, "", "working", t0))
	r.st.lookups.Wait()
	if r.spy.gets.Load() != 1 {
		t.Errorf("lookups %d, want 1", r.spy.gets.Load())
	}
}

func TestDeleteAfterHeldEventsKeepsOrder(t *testing.T) {
	r := newRig(t)
	r.hook(t, stateEv(acct, "", "working", t0))
	r.st.lookups.Wait()
	if _, err := r.s.DeleteSessions(ctx, session.ForgetQuery{AccountID: acct, SessionIDs: []string{sid}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"session.started", "session.state_changed", "session.deleted"}
	if fmt.Sprint(r.rec.types()) != fmt.Sprint(want) {
		t.Fatalf("types %v, want %v", r.rec.types(), want)
	}
	if r.clk.pending() != 0 {
		t.Error("timers left")
	}
}

func TestAccountsDoNotShareSlugs(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig) // account acc
	r.hook(t, stateEv("other", "", "working", t0))
	r.st.lookups.Wait()
	// The other account's event must not take acc's slug.
	if n := len(r.rec.all()); n != 0 {
		t.Fatalf("published %v for another account from acc's cache", r.rec.types())
	}
	r.clk.Advance(defaultResolveWait)
	got := r.rec.all()
	if len(got) != 2 {
		t.Fatalf("the other account's events were not published: %v", r.rec.types())
	}
	for _, e := range got {
		if e.Route.Account != "other" || e.Project != "" {
			t.Errorf("account %q project %q", e.Route.Account, e.Project)
		}
	}
}

func TestCacheIsBounded(t *testing.T) {
	c := newSlugCache(2)
	c.put("a", "1", "p1")
	c.put("a", "2", "p2")
	c.put("a", "3", "p3")
	if _, ok := c.get("a", "1", t0); ok {
		t.Error("oldest entry kept")
	}
	if _, ok := c.get("a", "3", t0); !ok {
		t.Error("newest entry lost")
	}
	c.put("a", "4", "")
	if c.has("a", "4") {
		t.Error("an empty slug was cached")
	}
}

func TestEveryEventTypeValidates(t *testing.T) {
	r := newRig(t)
	r.upsert(t, orig)
	r.hook(t, stateEv(acct, "", "working", t0))
	r.hook(t, session.Doc{"hook_event_name": session.ModelChangedEventName, "session_id": sid, "account_id": acct, "to": "m", "at": t0})
	if err := r.s.SetSessionMeta(ctx, acct, sid, session.Doc{"title": "t", "cwd": "/w"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.DeleteSessions(ctx, session.ForgetQuery{AccountID: acct, SessionIDs: []string{sid}}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, ty := range r.rec.types() {
		seen[ty] = true
	}
	for _, ty := range []string{"session.started", "session.updated", "session.state_changed", "session.model_changed", "session.deleted"} {
		if !seen[ty] {
			t.Errorf("%s was not emitted", ty)
		}
	}
	r.rec.validateAll(t)
}

// The tightened schemas refuse a payload that lacks what the decorator
// always sends.
func TestSchemasRequireTheFixedPayloads(t *testing.T) {
	build := func(typ string, d map[string]any) []byte {
		e, err := events.Build(events.Spec{Type: typ, Route: events.Route{Account: acct}, Subject: sid, At: t0, Data: d})
		if err != nil {
			t.Fatal(err)
		}
		e.ID, e.Epoch, e.Seq = "e-1", "e", 1
		raw, _ := json.Marshal(e)
		return raw
	}
	for typ, d := range map[string]map[string]any{
		"cloud.clued.session.started":       {"state": "working"},
		"cloud.clued.session.state_changed": {"from": "a", "at": "x"},
		"cloud.clued.session.model_changed": {"to": "m"},
		"cloud.clued.session.updated":       {},
		"cloud.clued.session.deleted":       {"count": 1},
	} {
		if err := events.ValidateEvent(build(typ, d)); err == nil {
			t.Errorf("%s accepted %v", typ, d)
		}
	}
}
