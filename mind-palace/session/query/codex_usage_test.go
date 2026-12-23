package query_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// The usage of Codex sessions: rollouts are stored as capture stores them,
// enriched, and asked for with the usage query. What it must say is read from
// the rollout's JSON here, without the adapter.

// codexTokens are Codex's counters. Input includes the cached and the
// written tokens.
type codexTokens struct {
	Input   int64 `json:"input_tokens"`
	Cached  int64 `json:"cached_input_tokens"`
	Written int64 `json:"cache_write_input_tokens"`
	Output  int64 `json:"output_tokens"`
}

func (n codexTokens) plus(o codexTokens) codexTokens {
	return codexTokens{n.Input + o.Input, n.Cached + o.Cached, n.Written + o.Written, n.Output + o.Output}
}

func (n codexTokens) minus(o codexTokens) codexTokens {
	return n.plus(codexTokens{-o.Input, -o.Cached, -o.Written, -o.Output})
}

// codexRequest is one token_usage_record; total is Codex's own total of the
// thread after it, which goes on from the total of the file's base.
type codexRequest struct {
	thread, response, model, day string
	ordinal                      int
	used, total                  codexTokens
}

// rolloutFile is one file as Codex wrote it.
type rolloutFile struct {
	text         []string
	thread, root string // the root is the thread itself, but for a subagent
	base         string // the thread the file goes on from, "" for none
	baseEnd      int    // the ordinal it goes on from
	requests     []codexRequest
}

func readRollout(t *testing.T, text []string) rolloutFile {
	t.Helper()
	f := rolloutFile{text: text}
	var counted, compactions codexTokens
	compacted := map[string]bool{}
	for i, l := range text {
		var line struct {
			Timestamp time.Time       `json:"timestamp"`
			Ordinal   int             `json:"ordinal"`
			Type      string          `json:"type"`
			Payload   json.RawMessage `json:"payload"`
		}
		must(t, json.Unmarshal([]byte(l), &line))
		switch line.Type {
		case "session_meta":
			var p struct {
				ID        string `json:"id"`
				SessionID string `json:"session_id"`
				Base      struct {
					ThreadID string `json:"thread_id"`
					End      int    `json:"end_ordinal_exclusive"`
				} `json:"history_base"`
			}
			must(t, json.Unmarshal(line.Payload, &p))
			if i == 0 { // a later one is copied from the parent
				f.thread, f.root, f.base, f.baseEnd = p.ID, p.SessionID, p.Base.ThreadID, p.Base.End
			}
		case "token_usage_record":
			var p struct {
				ThreadID   string      `json:"thread_id"`
				ResponseID string      `json:"response_id"`
				Model      string      `json:"model"`
				Usage      codexTokens `json:"usage"`
				Total      codexTokens `json:"thread_token_usage"`
			}
			must(t, json.Unmarshal(line.Payload, &p))
			f.requests = append(f.requests, codexRequest{p.ThreadID, p.ResponseID, p.Model,
				line.Timestamp.UTC().Format(time.DateOnly), line.Ordinal, p.Usage, p.Total})
		case "compacted":
			var p struct {
				ResponseID string `json:"compaction_response_id"`
			}
			must(t, json.Unmarshal(line.Payload, &p))
			compacted[p.ResponseID] = true
		case "event_msg":
			var p struct {
				Type string `json:"type"`
				Info struct {
					Total codexTokens `json:"total_token_usage"`
				} `json:"info"`
			}
			must(t, json.Unmarshal(line.Payload, &p))
			if p.Type == "token_count" {
				counted = p.Info.Total
			}
		}
	}
	// Codex keeps a second total, which its status line shows. The two differ
	// by the requests that made a compaction: only the thread's has them.
	for _, r := range f.requests {
		if compacted[r.response] {
			compactions = compactions.plus(r.used)
		}
	}
	if own := f.totalBefore(math.MaxInt); counted.plus(compactions) != own {
		t.Errorf("%s: the token_count total %+v and compactions of %+v are not the thread's total %+v", f.thread, counted, compactions, own)
	}
	return f
}

// totalBefore is Codex's total of the thread at that ordinal.
func (f rolloutFile) totalBefore(ordinal int) (total codexTokens) {
	for _, r := range f.requests {
		if r.thread == f.thread && r.ordinal < ordinal {
			total = r.total
		}
	}
	return total
}

// recordedRollouts are the recordings of each scenario, in the order of the
// time in their names.
func recordedRollouts(t *testing.T) map[string][]rolloutFile {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "agents", "codex", "testdata", "rollouts", "*", "*.jsonl"))
	must(t, err)
	if len(paths) == 0 {
		t.Fatal("no recordings")
	}
	out := map[string][]rolloutFile{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		must(t, err)
		scenario := filepath.Base(filepath.Dir(path))
		out[scenario] = append(out[scenario], readRollout(t, strings.Split(strings.TrimSpace(string(raw)), "\n")))
	}
	return out
}

// captureRollouts stores files as design 0041-he5 says: a thread as a session,
// its next file after the last line of the one before, and a subagent's file
// as subagent lines of the root's session. Then it runs the usage enricher.
func captureRollouts(t *testing.T, inner session.Store, files ...rolloutFile) *query.Service {
	t.Helper()
	st := linestore.Wrap(inner)
	next := map[string]int{}
	for _, f := range files {
		var main []session.TranscriptLine
		var sub []session.SubagentLine
		for i, text := range f.text {
			if f.thread != f.root {
				sub = append(sub, session.SubagentLine{SessionID: f.root, SubagentID: f.thread, Seq: i, AccountID: account, Agent: session.AgentCodex, Line: tail.DecodeLine(text)})
				continue
			}
			main = append(main, session.TranscriptLine{SessionID: f.thread, Seq: next[f.thread] + i, AccountID: account, Agent: session.AgentCodex, Line: tail.DecodeLine(text)})
		}
		next[f.thread] += len(f.text)
		must(t, st.UpsertSession(ctx, session.Session{SessionID: f.root, AccountID: account, Agent: session.AgentCodex, LastSeen: t0}))
		must(t, st.UpsertTranscriptLines(ctx, main))
		must(t, st.UpsertSubagentLines(ctx, sub))
	}
	e := enrichers.Usage
	e.BatchLimit = 10_000 // one pass reads every line
	must(t, enrich.Pass(ctx, st, []session.Enricher{e}, slog.New(slog.NewTextHandler(io.Discard, nil))))
	return &query.Service{Store: st, AccountID: account}
}

// ownTotals is what Codex says each session used: the last total of each of
// its files, less the total the file goes on from. A turn that was taken back
// is in the first file's total and not in the second's; it was still used.
func ownTotals(t *testing.T, files []rolloutFile) map[string]codexTokens {
	t.Helper()
	out := map[string]codexTokens{}
	for i, f := range files {
		if len(f.requests) == 0 || f.thread != f.root {
			continue
		}
		total := f.totalBefore(math.MaxInt)
		if f.base != "" {
			at := slices.IndexFunc(files[:i], func(b rolloutFile) bool { return b.thread == f.base })
			if at < 0 {
				t.Fatalf("the base %s of %s is not there", f.base, f.thread)
			}
			total = total.minus(files[at].totalBefore(f.baseEnd))
		}
		out[f.thread] = out[f.thread].plus(total)
	}
	return out
}

// requestCost is the price of one request in US dollars, at the rates of a
// long prompt when its own input is over the model's size.
func requestCost(r codexRequest) (usd float64, priced bool) {
	p, ok := session.DefaultModelPrices[r.model]
	if !ok {
		return 0, false
	}
	if r.used.Input > p.LongPromptTokens {
		p = *p.LongPrompt
	}
	fresh := r.used.Input - r.used.Cached - r.used.Written
	return (float64(fresh)*p.Input + float64(r.used.Written)*1.25*p.Input + float64(r.used.Cached)**p.CacheRead + float64(r.used.Output)*p.Output) / 1e6, true
}

// checkUsage compares the counters of a group with the requests it stands
// for: one message for each, and their cost, summed one by one.
func checkUsage(t *testing.T, name string, got query.UsageCounts, requests []codexRequest) {
	t.Helper()
	var sum codexTokens
	var usd float64
	var peak int64
	priced := false
	for _, r := range requests {
		sum, peak = sum.plus(r.used), max(peak, r.used.Input)
		if c, ok := requestCost(r); ok {
			usd, priced = usd+c, true
		}
	}
	want := query.UsageCounts{Messages: int64(len(requests)), InputTokens: sum.Input - sum.Cached - sum.Written, CacheCreationInputTokens: sum.Written,
		CacheReadInputTokens: sum.Cached, OutputTokens: sum.Output, PeakContextTokens: peak}
	wantCost := any(nil)
	if priced {
		wantCost = math.Round(usd*1e4) / 1e4
	}
	gotCost := cost(got.CostUSD)
	got.CostUSD = nil
	if got != want || gotCost != wantCost {
		t.Errorf("%s:\n got %+v, cost %v\nwant %+v, cost %v", name, got, gotCost, want, wantCost)
	}
}

// checkGroups compares every group of the report, and the total, with the
// requests of the captured files. Records of another thread are left out:
// they are the parent's.
func checkGroups(t *testing.T, svc *query.Service, files []rolloutFile) {
	t.Helper()
	keys := map[string]func(codexRequest) string{
		session.UsageBySession: func(r codexRequest) string { return r.thread },
		session.UsageByModel:   func(r codexRequest) string { return r.model },
		session.UsageByDay:     func(r codexRequest) string { return r.day },
	}
	for group, key := range keys {
		var all []codexRequest
		want := map[string][]codexRequest{}
		unpriced := map[string]bool{}
		for _, f := range files {
			for _, r := range f.requests {
				if f.thread != f.root || r.thread != f.thread {
					continue
				}
				all = append(all, r)
				want[key(r)] = append(want[key(r)], r)
				if _, ok := requestCost(r); !ok {
					unpriced[r.model] = true
				}
			}
		}
		r := usage(t, svc, query.UsageArgs{GroupBy: group})
		if len(r.Groups) != len(want) {
			t.Errorf("by %s: %d groups, want %d", group, len(r.Groups), len(want))
		}
		for _, g := range r.Groups {
			checkUsage(t, fmt.Sprintf("by %s, %s", group, g.Key), g.UsageCounts, want[g.Key])
			for _, m := range g.Models {
				ofModel := slices.DeleteFunc(slices.Clone(want[g.Key]), func(r codexRequest) bool { return r.model != m.Model })
				checkUsage(t, fmt.Sprintf("by %s, %s, %s", group, g.Key, m.Model), m.UsageCounts, ofModel)
			}
		}
		checkUsage(t, "by "+group+", total", r.Total, all)
		if got := slices.Sorted(maps.Keys(unpriced)); !slices.Equal(r.UnpricedModels, got) {
			t.Errorf("by %s: the models without a price are %v, want %v", group, r.UnpricedModels, got)
		}
	}
}

// checkOwnTotals compares the usage of each session with Codex's own total.
func checkOwnTotals(t *testing.T, svc *query.Service, want map[string]codexTokens) {
	t.Helper()
	got := map[string]codexTokens{}
	for _, g := range usage(t, svc, query.UsageArgs{}).Groups {
		got[g.Key] = codexTokens{g.InputTokens + g.CacheCreationInputTokens + g.CacheReadInputTokens, g.CacheReadInputTokens, g.CacheCreationInputTokens, g.OutputTokens}
	}
	if !maps.Equal(got, want) {
		t.Errorf("usage by session:\n got %+v\nCodex's own %+v", got, want)
	}
}

// TestCodexUsageEqualsCodexsOwnTotal captures the files of each scenario. A
// subagent's file is stored under its root and gives no usage: the enrichers
// do not read subagent lines, of Claude Code neither.
func TestCodexUsageEqualsCodexsOwnTotal(t *testing.T) {
	for scenario, files := range recordedRollouts(t) {
		t.Run(scenario, func(t *testing.T) {
			sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
				svc := captureRollouts(t, st, files...)
				own := ownTotals(t, files)
				// A request the API refused has no usage.
				if refused := scenario == "l-api-error"; (len(own) == 0) != refused {
					t.Fatalf("Codex's own totals are %+v", own)
				}
				checkOwnTotals(t, svc, own)
				checkGroups(t, svc, files)
			})
		})
	}
}

// TestCodexUsageOfASubagentsFile reads the subagent's file as a thread of its
// own, which shows that its records are read like any other's.
func TestCodexUsageOfASubagentsFile(t *testing.T) {
	child := recordedRollouts(t)["d-subagent"][1]
	if child.thread == child.root {
		t.Fatal("the second file is not the subagent's")
	}
	child.root = child.thread
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		svc := captureRollouts(t, st, child)
		checkOwnTotals(t, svc, map[string]codexTokens{child.thread: child.totalBefore(math.MaxInt)})
		checkGroups(t, svc, []rolloutFile{child})
	})
}

// TestCodexUsageOfAllRecordings keeps every session in one store: two
// scenarios hold a file of another one again, as it was or longer.
func TestCodexUsageOfAllRecordings(t *testing.T) {
	var files []rolloutFile
	recorded := recordedRollouts(t)
	for _, scenario := range slices.Sorted(maps.Keys(recorded)) {
		for _, f := range recorded[scenario] {
			again := func(o rolloutFile) bool { return o.text[0] == f.text[0] }
			if at := slices.IndexFunc(files, again); at >= 0 {
				files[at] = f
			} else {
				files = append(files, f)
			}
		}
	}
	days := map[string]bool{}
	for _, f := range files {
		for _, r := range f.requests {
			days[r.day] = true
		}
	}
	if len(days) < 2 {
		t.Fatalf("the recordings are of the days %v", days)
	}
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		svc := captureRollouts(t, st, files...)
		checkOwnTotals(t, svc, ownTotals(t, files))
		checkGroups(t, svc, files)
	})
}

// TestCodexUsageOfAForkThatCopiedItsParent: made from a legacy thread, a fork
// starts with its parent's records instead of a reference to them. No
// recording has one, so the recorded fork gets its parent's lines.
func TestCodexUsageOfAForkThatCopiedItsParent(t *testing.T) {
	files := recordedRollouts(t)["g-fork"]
	parent, fork := files[0], files[1]
	copied := readRollout(t, slices.Concat(fork.text[:1], parent.text, fork.text[1:]))
	if len(copied.requests) != len(parent.requests)+len(fork.requests) || copied.base != parent.thread {
		t.Fatalf("the copy has %d requests and the base %q", len(copied.requests), copied.base)
	}
	want := ownTotals(t, files)
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		svc := captureRollouts(t, st, parent, copied)
		checkOwnTotals(t, svc, want)
		checkGroups(t, svc, []rolloutFile{parent, copied})
	})
	// The parent need not have been captured.
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		svc := captureRollouts(t, st, copied)
		checkOwnTotals(t, svc, map[string]codexTokens{fork.thread: want[fork.thread]})
	})
}

// madeUpRollout is a thread with these requests, for what no recording has: a
// cache write, a long prompt, a second model. Codex's totals are added up.
func madeUpRollout(t *testing.T, thread string, requests ...codexRequest) rolloutFile {
	t.Helper()
	line := func(ordinal int, day, typ string, payload map[string]any) string {
		b, err := json.Marshal(map[string]any{"timestamp": day + "T23:59:59.999Z", "ordinal": ordinal, "type": typ, "payload": payload})
		must(t, err)
		return string(b)
	}
	text := []string{line(0, requests[0].day, "session_meta", map[string]any{"id": thread, "session_id": thread, "cwd": "/tmp/scratch"})}
	var total codexTokens
	for i, r := range requests {
		total = total.plus(r.used)
		text = append(text,
			line(2*i+1, r.day, "token_usage_record", map[string]any{"thread_id": thread, "session_id": thread, "turn_id": "turn-1", "model": r.model,
				"response_id": fmt.Sprintf("resp_%s_%d", thread, i), "usage": r.used, "turn_token_usage": total, "thread_token_usage": total}),
			line(2*i+2, r.day, "event_msg", map[string]any{"type": "token_count", "info": map[string]any{"total_token_usage": total}}))
	}
	return readRollout(t, text)
}

// TestCodexCostIsSummedByRequest: one request has a long prompt, the short
// ones beside it have one only together, and a model has no price.
func TestCodexCostIsSummedByRequest(t *testing.T) {
	const sol, luna, unknown = "gpt-6.2-sol", "gpt-6-luna", "gpt-9-nebula"
	const first, second = "2026-12-22", "2026-12-23"
	// Over the size a store splits at first, and not over this model's own.
	short := codexRequest{model: sol, day: first, used: codexTokens{Input: 120_000, Cached: 100_000, Written: 15_000, Output: 1000}}
	long := codexRequest{model: sol, day: second, used: codexTokens{Input: 280_000, Cached: 200_000, Written: 30_000, Output: 1000}}
	files := []rolloutFile{
		madeUpRollout(t, "thread-short", short, short, short),
		madeUpRollout(t, "thread-mixed", short, short, short, long,
			codexRequest{model: luna, day: second, used: codexTokens{Input: 12_389, Cached: 9600, Output: 5}},
			codexRequest{model: unknown, day: second, used: codexTokens{Input: 300_000, Cached: 1000, Output: 70}}),
		madeUpRollout(t, "thread-unknown", codexRequest{model: unknown, day: second, used: codexTokens{Input: 5000, Written: 4000, Output: 60}}),
	}
	// Per million tokens: $2 fresh, $2.50 written, $0.10 cached and $10 out,
	// and for a long prompt $4, $5, $0.20 and $15.
	const shortUSD = (5000*2 + 15_000*2.50 + 100_000*0.10 + 1000*10) / 1e6
	const longUSD = (50_000*4 + 30_000*5 + 200_000*0.20 + 1000*15) / 1e6
	const lunaUSD = (2789*0.10 + 9600*0.01 + 5*0.50) / 1e6
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		svc := captureRollouts(t, st, files...)
		checkOwnTotals(t, svc, ownTotals(t, files))
		checkGroups(t, svc, files)

		want := map[string]any{"thread-short": 3 * shortUSD, "thread-mixed": 3*shortUSD + longUSD + lunaUSD, "thread-unknown": nil}
		for _, g := range usage(t, svc, query.UsageArgs{}).Groups {
			if w, ok := want[g.Key].(float64); ok && (g.CostUSD == nil || math.Abs(*g.CostUSD-w) > 0.00005+1e-9) || !ok && g.CostUSD != nil {
				t.Errorf("%s costs %v, want %v", g.Key, cost(g.CostUSD), want[g.Key])
			}
		}

		// The budget has the same cost and the day's tokens.
		b, err := svc.Budget(ctx, query.BudgetArgs{SessionID: "thread-mixed", DayStart: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)})
		must(t, err)
		if math.Abs(b.SessionCostUSD-(3*shortUSD+longUSD+lunaUSD)) > 0.00005+1e-9 || b.SessionCostFrom != query.FromUsage {
			t.Errorf("the budget's session costs %v from %q", b.SessionCostUSD, b.SessionCostFrom)
		}
		if tokens := int64(281_000 + 12_394 + 300_070 + 5060); b.TodayTokens != tokens || math.Abs(b.TodayCostUSD-(longUSD+lunaUSD)) > 0.00005+1e-9 ||
			b.TodayPriced || !slices.Equal(b.Unpriced, []string{unknown}) {
			t.Errorf("today is %d tokens for %v without %v, want %d", b.TodayTokens, b.TodayCostUSD, b.Unpriced, tokens)
		}
	})
}

// TestCodexCostIsRoundedOnce: a request to a small model costs a fraction of
// a cent, so rounding the cost of each model before adding them shows.
func TestCodexCostIsRoundedOnce(t *testing.T) {
	request := func(model string) codexRequest {
		return codexRequest{model: model, day: "2026-12-22", used: codexTokens{Input: 12_389, Cached: 9600, Output: 5}}
	}
	files := []rolloutFile{madeUpRollout(t, "thread-1", request("gpt-6-luna"), request("gpt-5.6-luna"), request("gpt-6.2-sol"))}
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		svc := captureRollouts(t, st, files...)
		checkGroups(t, svc, files)
	})
}
