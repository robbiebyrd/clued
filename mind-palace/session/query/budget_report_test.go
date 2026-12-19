package query_test

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// budgetNow is the clock of the budget tests: an afternoon, so the day's
// usage and the six-hour window both lie within one UTC day.
var budgetNow = time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)

// limitEvent is a LimitsSampled event of acc's session sid, created at;
// the extra fields (context_window, rate_limits, cost, model) are merged
// in as given.
func limitEvent(sid, acc string, at time.Time, fields session.Doc) session.Doc {
	ev := session.Doc{
		"session_id": sid, "account_id": acc, "hook_event_name": session.LimitsEventName, "cwd": "/repo/a",
		"created_at": at, "sampled_at": at.UTC().Format(time.RFC3339Nano),
	}
	for k, v := range fields {
		ev[k] = v
	}
	return ev
}

// seedBudget stores, for the account: the current session "cur" with an
// older and a newer sample (37% of 1M, $164.03); an account sample of
// another session an hour old with both windows; a newer one with only the
// seven-day window; one 7 hours old with both windows, which is too old;
// another account's newer sample; and today's usage of a priced and an
// unpriced model, plus yesterday's.
func seedBudget(t *testing.T) session.Store {
	t.Helper()
	st := memsession.New()
	seedSession(t, st, account, "cur", "/repo/a", "git@github.com:o/a.git", budgetNow)
	seedSession(t, st, account, "other", "/repo/b", "git@github.com:o/b.git", budgetNow)
	window := func(used float64, resets int64) session.Doc {
		return session.Doc{"used_percentage": used, "resets_at": resets}
	}
	reset5h := budgetNow.Add(2 * time.Hour).Unix()
	reset7d := budgetNow.Add(3 * 24 * time.Hour).Unix()
	for _, ev := range []session.Doc{
		limitEvent("cur", account, budgetNow.Add(-30*time.Minute), session.Doc{
			"context_window": session.Doc{"context_window_size": 1000000, "used_percentage": 12},
			"model":          session.Doc{"id": "claude-fable-5-2", "display_name": "Fable 5.2"},
			"cost":           session.Doc{"total_cost_usd": 100.0},
		}),
		limitEvent("cur", account, budgetNow.Add(-2*time.Minute), session.Doc{
			"context_window": session.Doc{"context_window_size": 1000000, "used_percentage": 37.4},
			"model":          session.Doc{"id": "claude-opus-5-5", "display_name": "Opus 5.5"},
			"cost":           session.Doc{"total_cost_usd": 164.03},
		}),
		limitEvent("other", account, budgetNow.Add(-time.Hour), session.Doc{
			"rate_limits": session.Doc{"five_hour": window(12, reset5h), "seven_day": window(35, reset7d)},
		}),
		limitEvent("other", account, budgetNow.Add(-10*time.Minute), session.Doc{
			"rate_limits": session.Doc{"seven_day": window(40, reset7d)},
		}),
		limitEvent("other", account, budgetNow.Add(-7*time.Hour), session.Doc{
			"rate_limits": session.Doc{"five_hour": window(90, reset5h), "seven_day": window(90, reset7d)},
		}),
		limitEvent("x", foreign, budgetNow.Add(-time.Minute), session.Doc{
			"rate_limits": session.Doc{"five_hour": window(99, reset5h), "seven_day": window(99, reset7d)},
		}),
	} {
		must(t, st.InsertHookEvent(ctx, ev))
	}
	today := budgetNow.Add(-time.Hour).Format(time.RFC3339)
	yesterday := budgetNow.Add(-24 * time.Hour).Format(time.RFC3339)
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		{SessionID: "cur", Seq: 0, AccountID: account, Line: assistant("m1", "claude-sonnet-4-5", today, 100, 400)},
		{SessionID: "other", Seq: 0, AccountID: account, Line: assistant("m2", "claude-future-9", today, 50, 60)},
		{SessionID: "cur", Seq: 1, AccountID: account, Line: assistant("m0", "claude-sonnet-4-5", yesterday, 1e6, 1e6)},
	}))
	must(t, enrich.Pass(ctx, st, []session.Enricher{enrichers.Usage}, slog.New(slog.NewTextHandler(io.Discard, nil))))
	return st
}

// LimitSamples and UsageTotals complete countingStore (verify_test.go) for
// the budget's read path.
func (c *countingStore) LimitSamples(ctx context.Context, q session.LimitQuery) ([]session.Doc, error) {
	c.count("LimitSamples")
	return c.Store.LimitSamples(ctx, q)
}

func (c *countingStore) UsageTotals(ctx context.Context, q session.UsageQuery) ([]session.UsageTotal, error) {
	c.count("UsageTotals")
	return c.Store.UsageTotals(ctx, q)
}

func budgetDayStart() time.Time {
	y, m, d := budgetNow.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestBudgetReadsTheSessionTheAccountsLimitsAndToday(t *testing.T) {
	cs := &countingStore{Store: seedBudget(t)}
	svc := &query.Service{Store: cs, AccountID: account, Now: func() time.Time { return budgetNow }}
	b, err := svc.Budget(ctx, query.BudgetArgs{SessionID: "cur", DayStart: budgetDayStart()})
	must(t, err)

	if !b.HasContext || b.ContextPct != 37 || b.ContextSize != 1000000 || b.Model != "claude-opus-5-5" {
		t.Errorf("context = %v %d%% of %d, model %q; want the newest sample: 37%% of 1M, claude-opus-5-5", b.HasContext, b.ContextPct, b.ContextSize, b.Model)
	}
	if !b.ContextAt.Equal(budgetNow.Add(-2 * time.Minute)) {
		t.Errorf("ContextAt = %v", b.ContextAt)
	}
	if !b.HasSessionCost || b.SessionCostUSD != 164.03 {
		t.Errorf("session cost = %v %v", b.HasSessionCost, b.SessionCostUSD)
	}
	// Each window comes from the newest sample that has it: 7d from the
	// sample 10 minutes old, 5h from the one an hour old; the sample 7
	// hours old and the other account's are not read.
	if b.FiveHour == nil || b.FiveHour.UsedPct != 12 || !b.FiveHour.ResetsAt.Equal(time.Unix(budgetNow.Add(2*time.Hour).Unix(), 0)) {
		t.Errorf("five hour = %+v", b.FiveHour)
	}
	if b.SevenDay == nil || b.SevenDay.UsedPct != 40 || !b.SevenDay.ResetsAt.Equal(time.Unix(budgetNow.Add(72*time.Hour).Unix(), 0)) {
		t.Errorf("seven day = %+v", b.SevenDay)
	}
	if !b.LimitsAt.Equal(budgetNow.Add(-10 * time.Minute)) {
		t.Errorf("LimitsAt = %v, want the newest sample a window came from", b.LimitsAt)
	}
	// Today: m1 (100 in, 1000 cache read, 400 out) priced and m2 (50 in,
	// 1000 cache read, 60 out) unpriced; yesterday's m0 is left out.
	if b.TodayTokens != 100+1000+400+50+1000+60 {
		t.Errorf("TodayTokens = %d", b.TodayTokens)
	}
	if b.TodayCostUSD != 0.0066 || b.TodayPriced {
		t.Errorf("today cost = %v, priced %v; want 0.0066 and not priced", b.TodayCostUSD, b.TodayPriced)
	}
	if !reflect.DeepEqual(b.Unpriced, []string{"claude-future-9"}) {
		t.Errorf("Unpriced = %v", b.Unpriced)
	}
	if want := []string{"LimitSamples", "LimitSamples", "UsageTotals"}; !slices.Equal(cs.calls, want) {
		t.Errorf("store calls = %v, want %v", cs.calls, want)
	}
}

func TestBudgetWithoutSamplesIsNotAnError(t *testing.T) {
	st := memsession.New()
	seedSession(t, st, account, "cur", "/repo/a", "git@github.com:o/a.git", budgetNow)
	svc := &query.Service{Store: st, AccountID: account, Now: func() time.Time { return budgetNow }}
	b, err := svc.Budget(ctx, query.BudgetArgs{SessionID: "cur", DayStart: budgetDayStart()})
	must(t, err)
	if b.HasContext || b.HasSessionCost || b.FiveHour != nil || b.SevenDay != nil || !b.LimitsAt.IsZero() || b.Model != "" {
		t.Errorf("no samples = %+v", b)
	}
	if b.TodayTokens != 0 || b.TodayCostUSD != 0 || !b.TodayPriced || b.Unpriced == nil || len(b.Unpriced) != 0 {
		t.Errorf("no usage = %+v", b)
	}
}

func TestBudgetWithoutASessionReadsOnlyTheAccount(t *testing.T) {
	cs := &countingStore{Store: seedBudget(t)}
	svc := &query.Service{Store: cs, AccountID: account, Now: func() time.Time { return budgetNow }}
	b, err := svc.Budget(ctx, query.BudgetArgs{DayStart: budgetDayStart()})
	must(t, err)
	if b.HasContext || b.Model != "" || b.HasSessionCost {
		t.Errorf("no session, yet the context is %+v", b)
	}
	if b.FiveHour == nil || b.SevenDay == nil {
		t.Errorf("the account's limits are missing: %+v", b)
	}
	if want := []string{"LimitSamples", "UsageTotals"}; !slices.Equal(cs.calls, want) {
		t.Errorf("store calls = %v, want %v", cs.calls, want)
	}
}

func TestBudgetWindowWithoutAPercentageIsSkipped(t *testing.T) {
	st := memsession.New()
	for _, ev := range []session.Doc{
		limitEvent("s", account, budgetNow.Add(-time.Hour), session.Doc{
			"rate_limits": session.Doc{"five_hour": session.Doc{"used_percentage": 5}},
		}),
		// Newer, but its five-hour window says nothing: the older one wins.
		limitEvent("s", account, budgetNow.Add(-time.Minute), session.Doc{
			"rate_limits": session.Doc{"five_hour": session.Doc{"resets_at": 1797973200}},
		}),
	} {
		must(t, st.InsertHookEvent(ctx, ev))
	}
	svc := &query.Service{Store: st, AccountID: account, Now: func() time.Time { return budgetNow }}
	b, err := svc.Budget(ctx, query.BudgetArgs{DayStart: budgetDayStart()})
	must(t, err)
	if b.FiveHour == nil || b.FiveHour.UsedPct != 5 || !b.FiveHour.ResetsAt.IsZero() || b.SevenDay != nil {
		t.Errorf("five hour = %+v, seven day = %+v", b.FiveHour, b.SevenDay)
	}
}

// A window that has reset since its sample is not shown with its old
// share: the five-hour window below reset an hour ago.
func TestBudgetWindowThatHasResetIsSkipped(t *testing.T) {
	st := memsession.New()
	must(t, st.InsertHookEvent(ctx, limitEvent("s", account, budgetNow.Add(-2*time.Hour), session.Doc{
		"rate_limits": session.Doc{
			"five_hour": session.Doc{"used_percentage": 80, "resets_at": budgetNow.Add(-time.Hour).Unix()},
			"seven_day": session.Doc{"used_percentage": 30, "resets_at": budgetNow.Add(48 * time.Hour).Unix()},
		},
	})))
	svc := &query.Service{Store: st, AccountID: account, Now: func() time.Time { return budgetNow }}
	b, err := svc.Budget(ctx, query.BudgetArgs{DayStart: budgetDayStart()})
	must(t, err)
	if b.FiveHour != nil || b.SevenDay == nil || b.SevenDay.UsedPct != 30 {
		t.Errorf("five hour = %+v, seven day = %+v", b.FiveHour, b.SevenDay)
	}
}

func TestBudgetReportsAStoreFailure(t *testing.T) {
	svc := &query.Service{Store: failingLimits{memsession.New()}, AccountID: account}
	if _, err := svc.Budget(ctx, query.BudgetArgs{SessionID: "cur"}); err == nil {
		t.Fatal("want the store's error")
	}
}

type failingLimits struct{ session.Store }

func (failingLimits) LimitSamples(context.Context, session.LimitQuery) ([]session.Doc, error) {
	return nil, context.DeadlineExceeded
}
