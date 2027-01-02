package digest

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// A digest that has text is never replaced by one without, and the answer says which stay.
func TestADigestWithTextStaysWithoutContent(t *testing.T) {
	ctx := context.Background()
	st := seed(t)
	now := day1.AddDate(0, 0, 3)
	tick := func() time.Time { now = now.Add(time.Second); return now }
	on := newService(st, now)
	off := newService(&redact.Store{Store: st, MetadataOnly: true}, now)
	on.Now, off.Now = tick, tick
	day, _ := Day("2026-10-13")
	next, _ := Day("2026-10-14")
	days, _ := Range("2026-10-13", "2026-10-14")
	eng := &fakeEngine{}
	generate := func(svc *Service, p Period, force bool) Digest {
		t.Helper()
		d, err := svc.Generate(ctx, p, Options{}, eng, "", force)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	names := func(d Digest, ids ...string) bool {
		return slices.EqualFunc(d.Skipped, ids, func(line, id string) bool { return strings.HasPrefix(line, id+" has text and stays") })
	}
	first := generate(on, day, false)
	stored, runs := found(t, on), eng.runs

	if d := generate(off, day, true); d.Text != first.Text || !d.Cached || !names(d, "digest/2026-10-13") || eng.runs != runs {
		t.Errorf("forced without content = %+v after %d runs, want the stored one, its name and no run", d, eng.runs-runs)
	}
	if got := found(t, on); got != stored {
		t.Errorf("stored = %s, want %s", got, stored)
	}

	// A day that has none yet gets one without text, and that one can be replaced.
	for _, force := range []bool{false, true} {
		if d := generate(off, next, force); len(d.Skipped) != 0 || d.Cached {
			t.Errorf("a first digest = %+v, want a new one", d)
		}
		if got := found(t, on); got != stored+", digest/2026-10-14 " {
			t.Errorf("stored = %q, want the second day without text", got)
		}
	}

	// A day that is not over is made again without --force, and its newest digest is the one shown.
	now = day1.Add(time.Hour)
	if d := generate(off, day, false); d.Text != first.Text || !names(d, "digest/2026-10-13") {
		t.Errorf("today without content = %+v, want the stored one", d)
	}
	// A range names its days that stay, and the range itself.
	if d := generate(off, days, false); !names(d, "digest/2026-10-13") || d.Cached {
		t.Errorf("a range = %+v, want a new one that names its day", d)
	}
	now = day1.AddDate(0, 0, 4)
	generate(on, days, true)
	if d := generate(off, days, true); !names(d, "digest/2026-10-13..2026-10-14") || d.Text == "" {
		t.Errorf("a forced range = %+v, want the stored one", d)
	}

	// With content --force replaces as before.
	eng.prompts = nil
	if d := generate(on, day, true); d.Text == first.Text || len(d.Skipped) != 0 || !strings.Contains(found(t, on), "digest/2026-10-13 "+d.Text) {
		t.Errorf("forced with content = %+v, want a new text", d)
	}
}
