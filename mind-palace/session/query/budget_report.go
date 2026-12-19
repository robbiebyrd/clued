package query

import (
	"context"
	"math"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	// limitsWindow is how far back Budget looks for the account's usage
	// limits: a sample older than that says little about the five-hour
	// window.
	limitsWindow = 6 * time.Hour
	// limitsScan bounds the account samples Budget reads for the limits.
	limitsScan = 20
)

// BudgetArgs select a budget: the current session (its context fill and
// cost; "" reads the account's limits and the day's usage only) and when
// today began (local midnight), from which the day's usage counts.
type BudgetArgs struct {
	SessionID string
	DayStart  time.Time
}

// LimitWindow is one usage limit of the account (five-hour or seven-day):
// the share used, and when it resets (zero when the sample did not say).
type LimitWindow struct {
	UsedPct  int       `json:"used_pct"`
	ResetsAt time.Time `json:"resets_at"`
}

// BudgetReport is what Budget read. The context fill, model and cost are
// the current session's newest status-line sample (HasContext,
// HasSessionCost when it had them; ContextAt when it was taken). FiveHour
// and SevenDay are each from the account's newest sample of the last six
// hours that has that window, nil when none has; LimitsAt is the newer of
// those samples. The day's usage is every captured message of the account
// since DayStart's UTC day: its tokens, its estimated cost (of the priced
// models only), and the models the price table does not know (TodayPriced
// when there is none).
type BudgetReport struct {
	Model          string       `json:"model,omitempty"`
	ContextPct     int          `json:"context_pct"`
	ContextSize    int          `json:"context_size"`
	HasContext     bool         `json:"has_context"`
	ContextAt      time.Time    `json:"context_at"`
	FiveHour       *LimitWindow `json:"five_hour,omitempty"`
	SevenDay       *LimitWindow `json:"seven_day,omitempty"`
	LimitsAt       time.Time    `json:"limits_at"`
	SessionCostUSD float64      `json:"session_cost_usd"`
	HasSessionCost bool         `json:"has_session_cost"`
	TodayCostUSD   float64      `json:"today_cost_usd"`
	TodayPriced    bool         `json:"today_priced"`
	TodayTokens    int64        `json:"today_tokens"`
	Unpriced       []string     `json:"unpriced"`
}

// Budget reads the context fill, the usage limits and the day's cost in at
// most three store calls: the session's newest status-line sample, the
// account's samples of the last six hours (the newest twenty), and the
// usage totals by day. No sample at all is an answer with every Has flag
// false and no window, not an error.
func (s *Service) Budget(ctx context.Context, args BudgetArgs) (BudgetReport, error) {
	b := BudgetReport{Unpriced: []string{}}
	if args.SessionID != "" {
		samples, err := s.Store.LimitSamples(ctx, session.LimitQuery{
			AccountID: s.AccountID, SessionIDs: []string{args.SessionID}, Limit: 1,
		})
		if err != nil {
			return BudgetReport{}, err
		}
		if len(samples) > 0 {
			sessionSample(&b, samples[0])
		}
	}
	samples, err := s.Store.LimitSamples(ctx, session.LimitQuery{
		AccountID: s.AccountID, Since: s.now().Add(-limitsWindow), Limit: limitsScan,
	})
	if err != nil {
		return BudgetReport{}, err
	}
	for _, ev := range samples { // newest first
		limits := ev.Map("rate_limits")
		for _, w := range []struct {
			key string
			dst **LimitWindow
		}{{"five_hour", &b.FiveHour}, {"seven_day", &b.SevenDay}} {
			if *w.dst != nil {
				continue
			}
			if win, ok := limitWindow(limits.Map(w.key), s.now()); ok {
				*w.dst = &win
				if at := sampleTime(ev); at.After(b.LimitsAt) {
					b.LimitsAt = at
				}
			}
		}
		if b.FiveHour != nil && b.SevenDay != nil {
			break
		}
	}
	since := ""
	if !args.DayStart.IsZero() {
		// Usage is kept by UTC day: the day that holds local midnight
		// covers all of today, and at most the time zone's offset more.
		since = args.DayStart.UTC().Format(time.DateOnly)
	}
	usage, err := s.Usage(ctx, UsageArgs{GroupBy: session.UsageByDay, Since: since})
	if err != nil {
		return BudgetReport{}, err
	}
	b.TodayTokens = tokens(usage.Total)
	b.TodayCostUSD = costOrZero(usage.Total.CostUSD)
	b.Unpriced = append(b.Unpriced, usage.UnpricedModels...)
	b.TodayPriced = len(b.Unpriced) == 0
	return b, nil
}

// sessionSample fills the model, context fill and cost of the session's
// newest sample.
func sessionSample(b *BudgetReport, ev session.Doc) {
	model := ev.Map("model")
	if id, _ := model.String("id"); id != "" {
		b.Model = id
	} else {
		b.Model, _ = model.String("display_name")
	}
	cw := ev.Map("context_window")
	if pct, ok := number(cw["used_percentage"]); ok {
		b.HasContext, b.ContextPct = true, int(math.Round(pct))
		size, _ := number(cw["context_window_size"])
		b.ContextSize = int(size)
		b.ContextAt = sampleTime(ev)
	}
	if usd, ok := number(ev.Map("cost")["total_cost_usd"]); ok {
		b.HasSessionCost, b.SessionCostUSD = true, usd
	}
}

// limitWindow reads one rate_limits window: it counts only with a used
// percentage; resets_at (Unix seconds) is optional. A window that has
// reset since the sample says nothing about the use now and does not count
// (an older sample's window reset no later).
func limitWindow(w session.Doc, now time.Time) (LimitWindow, bool) {
	pct, ok := number(w["used_percentage"])
	if !ok {
		return LimitWindow{}, false
	}
	out := LimitWindow{UsedPct: int(math.Round(pct))}
	if resets, ok := number(w["resets_at"]); ok && resets > 0 {
		out.ResetsAt = time.Unix(int64(resets), 0)
		if out.ResetsAt.Before(now) {
			return LimitWindow{}, false
		}
	}
	return out, true
}

// sampleTime is when a sample was stored, else when it says it was taken.
func sampleTime(ev session.Doc) time.Time {
	if at, ok := ev["created_at"].(time.Time); ok && !at.IsZero() {
		return at
	}
	if s, _ := ev.String("sampled_at"); s != "" {
		if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return at
		}
	}
	return time.Time{}
}

// number reads a stored number whatever its decoded type; ok is false
// when v is no number.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}
