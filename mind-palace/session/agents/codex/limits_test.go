package codex_test

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
)

var t0 = time.Date(2026, 12, 22, 16, 31, 0, 0, time.UTC)

// rollout reads the records of one recorded rollout file.
func rollout(t *testing.T, path string) []session.Doc {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []session.Doc
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		recs = append(recs, decode(t, lines.Text()))
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return recs
}

func decode(t *testing.T, raw string) session.Doc {
	t.Helper()
	var rec session.Doc
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return rec
}

func TestLimitsInputOfTheRecordedRollouts(t *testing.T) {
	files, err := filepath.Glob("testdata/rollouts/*/*.jsonl")
	if err != nil || len(files) == 0 {
		t.Fatalf("no rollouts: %v", err)
	}
	for _, file := range files {
		samples := 0
		// The window of the day of the recording; Codex's own figure wavers
		// by a second between two responses.
		resets := []any{1797973442.0}
		if strings.Contains(filepath.Base(file), "2026-12-23T") {
			resets = []any{1798053470.0, 1798053471.0}
		}
		for i, rec := range rollout(t, file) {
			in, ok := codex.LimitsInput(rec)
			isCount := rec["type"] == "event_msg" && rec.Map("payload")["type"] == "token_count"
			if ok != isCount {
				t.Errorf("%s:%d: ok = %v for %v/%v", file, i+1, ok, rec["type"], rec.Map("payload")["type"])
			}
			if !ok {
				continue
			}
			samples++
			five, _ := in.RateLimits["five_hour"].(map[string]any)
			want := map[string]any{
				"five_hour": map[string]any{"used_percentage": 0.0, "resets_at": five["resets_at"]},
				"seven_day": map[string]any{"used_percentage": 0.0, "resets_at": 1798560242.0},
			}
			if !reflect.DeepEqual(in.RateLimits, want) || !slices.Contains(resets, five["resets_at"]) {
				t.Errorf("%s:%d: rate limits = %v", file, i+1, in.RateLimits)
			}
			used, _ := in.ContextWindow["used_percentage"].(float64)
			tokens, _ := rec.Map("payload").Map("info").Map("last_token_usage")["total_tokens"].(float64)
			if in.ContextWindow["context_window_size"] != 258400.0 || tokens <= 0 || math.Abs(used*258400/100-tokens) > 1e-6 {
				t.Errorf("%s:%d: context window = %v, want %v tokens", file, i+1, in.ContextWindow, tokens)
			}
		}
		// A request the API refused tells nothing of the limits.
		if refused := strings.Contains(file, "l-api-error"); (samples == 0) != refused {
			t.Errorf("%s: %d samples", file, samples)
		}
	}
}

// After /compact Codex writes an estimate of the new context as the last
// request's total, with every other counter 0.
func TestLimitsInputAfterACompaction(t *testing.T) {
	files, _ := filepath.Glob("testdata/rollouts/e-compact/*.jsonl")
	if len(files) != 1 {
		t.Fatalf("files = %v", files)
	}
	var used []float64
	for _, rec := range rollout(t, files[0]) {
		if in, ok := codex.LimitsInput(rec); ok {
			used = append(used, in.ContextWindow["used_percentage"].(float64))
		}
	}
	want := []float64{12997, 15592, 13051}
	if len(used) != len(want) {
		t.Fatalf("samples = %v", used)
	}
	for i, tokens := range want {
		if math.Abs(used[i]*258400/100-tokens) > 1e-6 {
			t.Errorf("sample %d: %v%% is not %v tokens", i, used[i], tokens)
		}
	}
}

func TestLimitsInput(t *testing.T) {
	window := func(used float64, more ...any) map[string]any {
		w := map[string]any{"used_percentage": used}
		if len(more) > 0 {
			w["resets_at"] = more[0]
		}
		return w
	}
	cases := []struct {
		name, payload   string
		context, limits map[string]any
	}{
		{"placed by length, not by position",
			`{"rate_limits":{"primary":{"used_percent":40.5,"window_minutes":10080,"resets_at":1798560242},"secondary":{"used_percent":12,"window_minutes":300,"resets_at":1797973442}}}`,
			nil, map[string]any{"five_hour": window(12, 1797973442.0), "seven_day": window(40.5, 1798560242.0)}},
		{"only a weekly window, as primary",
			`{"info":null,"rate_limits":{"limit_id":null,"primary":{"used_percent":3,"window_minutes":10080,"resets_at":1798560242},"secondary":null}}`,
			nil, map[string]any{"seven_day": window(3, 1798560242.0)}},
		{"a window of another length is left out",
			`{"rate_limits":{"primary":{"used_percent":70,"window_minutes":1440,"resets_at":1798560242},"secondary":{"used_percent":5,"window_minutes":300}}}`,
			nil, map[string]any{"five_hour": window(5)}},
		{"a window without a length or a use says nothing",
			`{"rate_limits":{"primary":{"used_percent":70,"window_minutes":null},"secondary":{"used_percent":null,"window_minutes":300,"resets_at":1797973442}}}`,
			nil, nil},
		{"no reset time",
			`{"rate_limits":{"primary":{"used_percent":70,"window_minutes":300,"resets_at":null},"secondary":{"used_percent":7,"window_minutes":10080,"resets_at":"soon"}}}`,
			nil, map[string]any{"five_hour": window(70), "seven_day": window(7)}},
		{"wrong types",
			`{"info":[1],"rate_limits":{"primary":{"used_percent":"70","window_minutes":300},"secondary":"weekly"}}`,
			nil, nil},
		{"another meter than the account's",
			`{"rate_limits":{"limit_id":"codex_other","primary":{"used_percent":90,"window_minutes":300,"resets_at":1797973442}}}`,
			nil, nil},
		{"a request larger than the window",
			`{"info":{"last_token_usage":{"total_tokens":300},"model_context_window":200}}`,
			map[string]any{"context_window_size": 200.0, "used_percentage": 100.0}, nil},
		{"a request that did not fit",
			`{"info":{"total_token_usage":{"input_tokens":0,"total_tokens":200},"last_token_usage":{"input_tokens":0,"total_tokens":0},"model_context_window":200}}`,
			map[string]any{"context_window_size": 200.0, "used_percentage": 100.0}, nil},
		{"compacted after a request that did not fit",
			`{"info":{"total_token_usage":{"input_tokens":0,"total_tokens":200},"last_token_usage":{"input_tokens":0,"total_tokens":50},"last_usage_includes_reasoning":true,"model_context_window":200}}`,
			map[string]any{"context_window_size": 200.0, "used_percentage": 25.0}, nil},
		{"a size without a use",
			`{"info":{"last_token_usage":{"total_tokens":null},"model_context_window":200}}`,
			map[string]any{"context_window_size": 200.0}, nil},
		{"a use without a size",
			`{"info":{"last_token_usage":{"total_tokens":100},"model_context_window":null}}`,
			nil, nil},
		{"a size of 0", `{"info":{"last_token_usage":{"total_tokens":100},"model_context_window":0}}`, nil, nil},
		{"nothing", `{"info":null,"rate_limits":null}`, nil, nil},
	}
	for _, c := range cases {
		payload := decode(t, c.payload)
		payload["type"] = "token_count"
		in, ok := codex.LimitsInput(session.Doc{"type": "event_msg", "payload": map[string]any(payload)})
		if ok != (c.context != nil || c.limits != nil) {
			t.Errorf("%s: ok = %v", c.name, ok)
		}
		if !reflect.DeepEqual(in, limits.Input{ContextWindow: c.context, RateLimits: c.limits}) {
			t.Errorf("%s: %+v", c.name, in)
		}
	}
	for _, raw := range []string{`null`, `{}`, `{"type":"event_msg"}`, `{"type":"event_msg","payload":"token_count"}`,
		`{"type":"event_msg","payload":{"type":"agent_message","rate_limits":{"primary":{"used_percent":1,"window_minutes":300}}}}`,
		`{"type":"response_item","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":1,"window_minutes":300}}}}`} {
		if in, ok := codex.LimitsInput(decode(t, raw)); ok || !reflect.DeepEqual(in, limits.Input{}) {
			t.Errorf("%s: %+v, %v", raw, in, ok)
		}
	}
}

// A record read back from MongoDB holds integers, not only float64.
func TestLimitsInputOfIntegers(t *testing.T) {
	in, ok := codex.LimitsInput(session.Doc{"type": "event_msg", "payload": session.Doc{"type": "token_count",
		"info":        session.Doc{"last_token_usage": session.Doc{"total_tokens": int32(50)}, "model_context_window": int64(200)},
		"rate_limits": session.Doc{"primary": session.Doc{"used_percent": int32(12), "window_minutes": int64(300), "resets_at": 1797973442}}}})
	s := in.Sample(t0)
	if !ok || s.ContextUsed != 25 || s.FiveHourUsed != 12 || s.FiveHourResets != 1797973442 || s.SevenDayUsed != -1 {
		t.Errorf("%+v, %v", s, ok)
	}
}

func TestLimitsInputIsSampled(t *testing.T) {
	record := func(tokens, used string) limits.Input {
		in, ok := codex.LimitsInput(decode(t, `{"type":"event_msg","payload":{"type":"token_count",
			"info":{"last_token_usage":{"total_tokens":`+tokens+`},"model_context_window":258400},
			"rate_limits":{"limit_id":"codex","primary":{"used_percent":`+used+`,"window_minutes":300,"resets_at":1797973442}}}}`))
		if !ok {
			t.Fatal("no input")
		}
		in.SessionID = "s1"
		return in
	}
	first := record("12000", "0.0").Sample(t0)
	if !limits.Due(nil, first) {
		t.Error("the first sample is not stored")
	}
	if limits.Due(&first, record("12100", "0.0").Sample(t0.Add(time.Minute))) {
		t.Error("a sample that did not move is stored")
	}
	if !limits.Due(&first, record("12100", "1.0").Sample(t0.Add(time.Minute))) {
		t.Error("a moved usage window is not stored")
	}
	if !limits.Due(&first, record("20000", "0.0").Sample(t0.Add(time.Minute))) {
		t.Error("a fuller context is not stored")
	}
	in := record("25840", "7")
	if err := in.Validate(); err != nil {
		t.Error(err)
	}
	if got, want := in.Line(), "ctx 10% of 258400 · 5h 7%"; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}
