package digest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// said is an engine that answers with its text.
type said struct{ text string }

func (*said) Name() string { return "said" }
func (e *said) Run(context.Context, string, string) (string, float64, error) {
	return e.text, 0, nil
}

// failing is a store whose insert or delete of memory fails when told to.
type failing struct {
	session.Store
	insert, remove error
}

func (f *failing) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	if f.insert != nil {
		return f.insert
	}
	return f.Store.InsertHookEvent(ctx, ev)
}

func (f *failing) DeleteMemory(ctx context.Context, d session.MemoryDelete) (int, error) {
	if f.remove != nil {
		return 0, f.remove
	}
	return f.Store.DeleteMemory(ctx, d)
}

// found is what a search finds of the digests: "<file> <text>", sorted.
func found(t *testing.T, svc *Service) string {
	t.Helper()
	hits, err := svc.Query.SearchMemory(context.Background(), query.SearchMemoryArgs{Kind: Kind})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, h := range hits {
		if h.ID+".md" != h.File {
			t.Errorf("the digest %s has the id %q in a search", h.File, h.ID)
		}
		out = append(out, h.ID+" "+h.Text)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func TestForceReplacesThePeriodsDigests(t *testing.T) {
	ctx := context.Background()
	st := &failing{Store: seed(t)}
	now := day1.AddDate(0, 0, 3)
	svc := newService(st, now)
	svc.Now = func() time.Time { now = now.Add(time.Second); return now }
	day, _ := Day("2026-10-13")
	days, _ := Range("2026-10-13", "2026-10-14")
	eng := &said{}
	generate := func(p Period, text string, force bool) (Digest, error) {
		eng.text = text
		return svc.Generate(ctx, p, Options{}, eng, "", force)
	}
	must := func(_ Digest, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	shown := func(p Period, want string) {
		t.Helper()
		if d, err := svc.Cached(ctx, p); err != nil || d == nil || d.Text != want {
			t.Errorf("the digest of %s = %+v (%v), want %q", p, d, err, want)
		}
	}
	must(generate(day, "one", false))
	must(generate(days, "range", false)) // also makes the digest of the 14th

	// What an earlier version left: several digests of one period.
	for _, text := range []string{"old a", "old b"} {
		if err := svc.store(ctx, Digest{Scope: ScopeDay, From: "2026-10-13", To: "2026-10-13", Text: text, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	const others = "digest/2026-10-13..2026-10-14 range, digest/2026-10-14 range"
	must(generate(day, "two", true))
	if got := found(t, svc); got != "digest/2026-10-13 two, "+others {
		t.Errorf("after a forced day: %s", got)
	}
	shown(day, "two")
	shown(days, "range")

	// The same text again stays the one record.
	must(generate(day, "two", true))
	if got := found(t, svc); got != "digest/2026-10-13 two, "+others {
		t.Errorf("after the same text: %s", got)
	}

	// A failure to store keeps the old one; a failure to remove is an error,
	// with the new one stored and shown, and the next forced run cleans up.
	st.insert = errors.New("store down")
	if _, err := generate(day, "three", true); !errors.Is(err, st.insert) {
		t.Errorf("a failed insert: %v", err)
	}
	shown(day, "two")
	st.insert, st.remove = nil, errors.New("delete down")
	if _, err := generate(day, "three", true); !errors.Is(err, st.remove) {
		t.Errorf("a failed delete: %v", err)
	}
	shown(day, "three")
	st.remove = nil
	must(generate(day, "four", true))
	if got := found(t, svc); got != "digest/2026-10-13 four, "+others {
		t.Errorf("after the retry: %s", got)
	}

	// A forced range replaces the range and leaves its days.
	must(generate(days, "range again", true))
	if got := found(t, svc); got != "digest/2026-10-13 four, digest/2026-10-13..2026-10-14 range again, digest/2026-10-14 range" {
		t.Errorf("after a forced range: %s", got)
	}
}

// A removed digest is gone for every reader: nothing is stored for the
// period, a range prompt leaves the day out, and the next run makes it again.
func TestARemovedDigestIsMadeAgainOnlyByARun(t *testing.T) {
	ctx := context.Background()
	st := seed(t)
	svc := newService(st, day1.AddDate(0, 0, 3))
	day, _ := Day("2026-10-13")
	days, _ := Range("2026-10-13", "2026-10-14")
	eng := &fakeEngine{}
	if _, err := svc.Generate(ctx, day, Options{}, eng, "", false); err != nil {
		t.Fatal(err)
	}
	events, err := st.MemoryEvents(ctx, session.MemoryQuery{AccountID: account, Kinds: []string{Kind}})
	if err != nil || len(events) != 1 {
		t.Fatalf("stored = %v (%v)", events, err)
	}
	hash, _ := events[0].Map("memory").String("hash")
	if n, err := st.DeleteMemory(ctx, session.MemoryDelete{AccountID: account, Hashes: []string{hash}}); n != 1 || err != nil {
		t.Fatalf("deleted %d (%v)", n, err)
	}
	if d, err := svc.Cached(ctx, day); d != nil || err != nil {
		t.Errorf("still shown: %+v (%v)", d, err)
	}
	if prompt, _, err := svc.Prompt(ctx, days, Options{}); err != nil || strings.Contains(prompt, "<day ") {
		t.Errorf("the range prompt still has the day (%v):\n%s", err, prompt)
	}
	if d, err := svc.Generate(ctx, day, Options{}, eng, "", false); err != nil || d.Cached || eng.runs != 2 {
		t.Errorf("the next run = %+v (%v), runs %d", d, err, eng.runs)
	}
}
