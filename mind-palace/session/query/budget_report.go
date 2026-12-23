package query

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
)

const (
	// limitsWindow is how far back Budget looks for the account's usage
	// limits: a sample older than that says little about the five-hour
	// window.
	limitsWindow = 6 * time.Hour
	// sizeWindow is how far back Budget looks for a status-line sample
	// that gives the context window size of a model, when the context comes
	// from the transcript.
	sizeWindow = 7 * 24 * time.Hour
	// limitsScan bounds the account samples Budget reads for the limits
	// (and the window size).
	limitsScan = 20
	// contextScan bounds the session's newest transcript lines Budget reads
	// for the newest main-thread request.
	contextScan = 50
	// oneMillion is the context window of a model tagged [1m].
	oneMillion = 1_000_000
)

// Where a budget's context and session cost come from.
const (
	FromStatusLine = "status-line"
	FromTranscript = "transcript"
	FromUsage      = "usage"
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

// BudgetReport is what Budget read.
//
// The context (HasContext) is ContextTokens tokens in use, ContextPct of a
// ContextSize-token window (both 0 when the size is unknown), as of
// ContextAt. ContextFrom says where it comes from: "status-line" (the
// session's newest status-line sample) or "transcript" (the usage of the
// session's newest main-thread request, when no sample is as new). Model is
// the session's model, from the same source.
//
// The session's cost (HasSessionCost) is Claude Code's own when a sample
// had it (SessionCostFrom "status-line"), else the estimate of its priced
// usage ("usage"). FiveHour and SevenDay are each from the account's newest
// sample of the last six hours that has that window, nil when none has;
// LimitsAt is the newer of those samples. The day's usage is every captured
// message of the account since DayStart's UTC day: its tokens, its
// estimated cost (of the priced models only), and the models the price
// table does not know (TodayPriced when there is none).
type BudgetReport struct {
	Model           string       `json:"model,omitempty"`
	ContextPct      int          `json:"context_pct"`
	ContextSize     int          `json:"context_size"`
	ContextTokens   int          `json:"context_tokens"`
	HasContext      bool         `json:"has_context"`
	ContextAt       time.Time    `json:"context_at"`
	ContextFrom     string       `json:"context_from,omitempty"`
	FiveHour        *LimitWindow `json:"five_hour,omitempty"`
	SevenDay        *LimitWindow `json:"seven_day,omitempty"`
	LimitsAt        time.Time    `json:"limits_at"`
	SessionCostUSD  float64      `json:"session_cost_usd"`
	HasSessionCost  bool         `json:"has_session_cost"`
	SessionCostFrom string       `json:"session_cost_from,omitempty"`
	TodayCostUSD    float64      `json:"today_cost_usd"`
	TodayPriced     bool         `json:"today_priced"`
	TodayTokens     int64        `json:"today_tokens"`
	Unpriced        []string     `json:"unpriced"`
}

// Budget reads the context, the usage limits and the costs. With a
// session it makes at most five store calls: the session's newest
// status-line sample, its newest 50 transcript lines, the account's newest
// twenty samples (of the last six hours, or of the last seven days when
// the context came from the transcript and its window size is needed), the
// usage totals by day and, without a status-line cost, the session's usage
// totals. Without a session it makes the second and fourth only.
//
// The transcript's context wins over the sample unless the sample was
// taken after the newest main-thread request with usage: a client that
// runs no status-line command (the VSCode extension) has only the
// transcript. Its window size is that of the account's newest sample of the
// same model id within seven days, else 1M for a model tagged [1m], else
// unknown. No sample and no transcript is an answer with every Has flag
// false and no window, not an error.
func (s *Service) Budget(ctx context.Context, args BudgetArgs) (BudgetReport, error) {
	b := BudgetReport{Unpriced: []string{}}
	var own session.Doc // the session's newest sample
	needSize := false
	if args.SessionID != "" {
		samples, err := s.Store.LimitSamples(ctx, session.LimitQuery{
			AccountID: s.AccountID, SessionIDs: []string{args.SessionID}, Limit: 1,
		})
		if err != nil {
			return BudgetReport{}, err
		}
		if len(samples) > 0 {
			own = samples[0]
			sessionSample(&b, own)
		}
		lines, err := s.Store.TranscriptLines(ctx, session.LineQuery{
			AccountID: s.AccountID, SessionID: args.SessionID, Limit: contextScan, Descending: true,
		})
		if err != nil {
			return BudgetReport{}, err
		}
		if req, ok := newestRequest(lines); ok && (!b.HasContext || req.at.After(b.ContextAt)) {
			b.HasContext, b.ContextFrom = true, FromTranscript
			b.ContextTokens, b.ContextAt = req.tokens, req.at
			b.ContextPct, b.ContextSize = 0, 0
			b.Model = req.model
			// The transcript names the API model; the session's sample of
			// the same model keeps the [1m] tag it may carry.
			if id := modelID(own); id != "" && session.NormalizeModelID(id) == session.NormalizeModelID(req.model) {
				b.Model = id
			}
			needSize = true
		}
	}
	window := limitsWindow
	if needSize {
		window = sizeWindow
	}
	limitsSince := s.now().Add(-limitsWindow)
	samples, err := s.Store.LimitSamples(ctx, session.LimitQuery{
		AccountID: s.AccountID, Since: s.now().Add(-window), Limit: limitsScan,
	})
	if err != nil {
		return BudgetReport{}, err
	}
	for _, ev := range samples { // newest first
		at := sampleTime(ev)
		if needSize && b.ContextSize == 0 {
			b.ContextSize = windowSize(ev, b.Model)
		}
		if at.Before(limitsSince) {
			continue
		}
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
				if at.After(b.LimitsAt) {
					b.LimitsAt = at
				}
			}
		}
		if b.FiveHour != nil && b.SevenDay != nil && (!needSize || b.ContextSize > 0) {
			break
		}
	}
	if needSize {
		if b.ContextSize == 0 && own != nil && !sampleTime(own).Before(s.now().Add(-sizeWindow)) {
			b.ContextSize = windowSize(own, b.Model)
		}
		if b.ContextSize == 0 && strings.HasSuffix(strings.ToLower(b.Model), "[1m]") {
			b.ContextSize = oneMillion
		}
		if b.ContextSize > 0 {
			b.ContextPct = int(math.Round(float64(b.ContextTokens) * 100 / float64(b.ContextSize)))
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
	if args.SessionID != "" && !b.HasSessionCost {
		// SessionIDs, not SessionID: the session's usage in one store call.
		spent, err := s.Usage(ctx, UsageArgs{GroupBy: session.UsageBySession, SessionIDs: []string{args.SessionID}})
		if err != nil {
			return BudgetReport{}, err
		}
		if spent.Total.CostUSD != nil {
			b.HasSessionCost, b.SessionCostUSD, b.SessionCostFrom = true, *spent.Total.CostUSD, FromUsage
		}
	}
	return b, nil
}

// request is the newest main-thread request a transcript shows: the tokens
// its context held (prompt and reply), its model and when it was written.
type request struct {
	tokens int
	model  string
	at     time.Time
}

// newestRequest finds, in stored transcript lines newest first, the newest
// request of the session's own main thread that reports its tokens: not one
// of a side thread, nor one of another thread, whose records a copied thread
// holds. Its context is what went in, cached or not, and what came out. ok is
// false when none has.
func newestRequest(lines []session.Doc) (request, bool) {
	for _, d := range lines {
		r := agentline.OfDoc(d)
		own, _ := d.String("session_id")
		if r.SideThread || r.Model == "" || r.ThreadID != "" && r.ThreadID != own {
			continue
		}
		var total int64
		for _, e := range r.Events {
			if e.Step != nil && e.Step.Metrics != nil {
				total = e.Step.Metrics.InputTokens + e.Step.Metrics.OutputTokens
				break
			}
		}
		if total == 0 {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, r.Timestamp)
		if at.IsZero() {
			at, _ = d["created_at"].(time.Time)
		}
		return request{tokens: int(total), model: r.Model, at: at}, true
	}
	return request{}, false
}

// usageTokens sums a status-line sample's usage object: its input_tokens, cache_read_input_tokens,
// cache_creation_input_tokens and output_tokens: the context a request
// held with its reply.
func usageTokens(usage session.Doc) int {
	total := 0.0
	for _, k := range []string{"input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "output_tokens"} {
		if n, ok := number(usage[k]); ok && n > 0 {
			total += n
		}
	}
	return int(total)
}

// windowSize is the context window size of a sample of model (its
// model.id), 0 when the sample is of another model or does not say.
func windowSize(ev session.Doc, model string) int {
	if model == "" || modelID(ev) != model {
		return 0
	}
	size, _ := number(ev.Map("context_window")["context_window_size"])
	return int(size)
}

// modelID is a sample's model.id, "" for no sample.
func modelID(ev session.Doc) string {
	id, _ := ev.Map("model").String("id")
	return id
}

// sessionSample fills the model, context fill and cost of the session's
// newest sample. Its tokens are the sum of context_window.current_usage,
// else the share of the size.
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
		b.ContextFrom = FromStatusLine
		b.ContextTokens = usageTokens(cw.Map("current_usage"))
		if b.ContextTokens == 0 && size > 0 {
			b.ContextTokens = int(math.Round(pct * size / 100))
		}
	}
	if usd, ok := number(ev.Map("cost")["total_cost_usd"]); ok {
		b.HasSessionCost, b.SessionCostUSD, b.SessionCostFrom = true, usd, FromStatusLine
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
