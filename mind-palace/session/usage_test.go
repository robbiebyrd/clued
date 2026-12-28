package session

import (
	"encoding/json"
	"math"
	"testing"
)

func TestPriceForMatchesModelIDsAndTheirSnapshots(t *testing.T) {
	cases := []struct {
		model     string
		overrides map[string]ModelPrice
		input     float64
		output    float64
		ok        bool
	}{
		{"claude-fable-5-2", nil, 8, 40, true},
		{"claude-mythos-5-2", nil, 8, 40, true},
		{"claude-fable-5-1", nil, 10, 50, true},
		{"claude-opus-5-6", nil, 4, 20, true},
		{"claude-opus-5-5", nil, 4, 20, true},
		{"claude-opus-5", nil, 5, 25, true},
		{"claude-sonnet-5-6", nil, 2, 10, true},
		{"claude-sonnet-5-5", nil, 2, 10, true},
		{"claude-sonnet-4-6", nil, 3, 15, true},
		{"claude-haiku-5-5", nil, 0.10, 0.50, true},
		{"claude-opus-4-20250514", nil, 15, 75, true},
		{"claude-opus-4-1-20250805", nil, 15, 75, true},
		{"claude-sonnet-4-5-20250929", nil, 3, 15, true},
		{"claude-haiku-4-5@20251001", nil, 1, 5, true},
		{"anthropic.claude-sonnet-4-5-20250929-v1:0", nil, 3, 15, true},
		{"us.anthropic.claude-opus-4-1-20250805-v1:0", nil, 15, 75, true},
		{"claude-3-5-haiku-20241022", nil, 0.80, 4, true},
		// Bedrock: regional and global inference profiles, ARNs, versions.
		{"global.anthropic.claude-sonnet-4-5-20250929-v1:0", nil, 3, 15, true},
		{"eu.anthropic.claude-haiku-4-5-20251001-v1:0", nil, 1, 5, true},
		{"apac.anthropic.claude-sonnet-4-20250514-v1:0", nil, 3, 15, true},
		{"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-opus-4-1-20250805-v1:0", nil, 15, 75, true},
		{"anthropic.claude-3-5-haiku-20241022-v1:0", nil, 0.80, 4, true},
		{"anthropic.claude-opus-4-1-20250805-v2", nil, 15, 75, true},
		// Vertex AI: @snapshot ids and publisher paths.
		{"claude-opus-4-1@20250805", nil, 15, 75, true},
		{"claude-sonnet-4-5@20250929", nil, 3, 15, true},
		{"publishers/anthropic/models/claude-sonnet-4@20250514", nil, 3, 15, true},
		{"Claude-Sonnet-4-5[1m]", nil, 3, 15, true},
		{"us.anthropic.claude-opus-5-9-20270101-v1:0", nil, 0, 0, false}, // a newer model, on Bedrock too
		{"us.anthropic.claude-unknown-9-v1:0", map[string]ModelPrice{"claude-unknown-9": {Input: 2, Output: 4}}, 2, 4, true},
		{"claude-opus-5-9", nil, 0, 0, false},   // a newer model is not priced as Opus 5
		{"claude-sonnet-4-7", nil, 0, 0, false}, // nor as Sonnet 4
		{"claude-opus-4-5x", nil, 0, 0, false},  // a suffix that is no snapshot
		// OpenAI, whose snapshots are dated with dashes.
		{"gpt-6-luna", nil, 0.10, 0.50, true},
		{"gpt-5.5-2026-04-23", nil, 5, 30, true},
		{"gpt-6-luna-healthcare", nil, 0, 0, false},
		{"gpt-6.4-sol", nil, 0, 0, false},
		{"claude-unknown-9", nil, 0, 0, false},
		{"claude-unknown-9", map[string]ModelPrice{"claude-unknown": {Input: 2, Output: 4}}, 2, 4, true},
		{"claude-sonnet-4-5", map[string]ModelPrice{"claude-sonnet-4-5": {Input: 9, Output: 9}}, 9, 9, true},
		{"claude-sonnet-4-5", map[string]ModelPrice{"claude": {Input: 1, Output: 1}, "claude-sonnet": {Input: 2, Output: 2}}, 2, 2, true},
	}
	for _, c := range cases {
		got, ok := PriceFor(c.model, c.overrides)
		if got.Input != c.input || got.Output != c.output || ok != c.ok {
			t.Errorf("PriceFor(%q, %v) = %v/%v, %v; want %v/%v, %v", c.model, c.overrides, got.Input, got.Output, ok, c.input, c.output, c.ok)
		}
	}
}

func TestNormalizeModelID(t *testing.T) {
	for in, want := range map[string]string{
		"claude-opus-4-1":                                      "claude-opus-4-1",
		"claude-opus-4-1-20250805":                             "claude-opus-4-1",
		"us.anthropic.claude-opus-4-1-20250805-v1:0":           "claude-opus-4-1",
		"global.anthropic.claude-sonnet-4-5-20250929-v1:0":     "claude-sonnet-4-5",
		"claude-haiku-4-5@20251001":                            "claude-haiku-4-5",
		"publishers/anthropic/models/claude-sonnet-4@20250514": "claude-sonnet-4",
		"claude-sonnet-4-5[1m]":                                "claude-sonnet-4-5",
		"claude-opus-4-5x":                                     "claude-opus-4-5x",
		" GPT-5 ":                                              "gpt-5",
		"gpt-5.5-2026-04-23":                                   "gpt-5.5",
		"gpt-6.2-sol":                                          "gpt-6.2-sol",
		"claude-opus-4-1-2025-08-05":                           "claude-opus-4-1-2025-08-05",
	} {
		if got := NormalizeModelID(in); got != want {
			t.Errorf("NormalizeModelID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCostWeighsTheCacheTokens(t *testing.T) {
	total := UsageTotal{InputTokens: 1_000_000, CacheCreationInputTokens: 3_000_000, CacheCreation1hTokens: 1_000_000,
		CacheReadInputTokens: 10_000_000, OutputTokens: 1_000_000}
	cases := []struct {
		model string
		want  float64
	}{
		// input 1M×$3 + 5-minute writes 2M×1.25×$3 + 1-hour writes 1M×2×$3 + reads 10M×0.1×$3 + output 1M×$15
		{"claude-sonnet-4-5", 3 + 7.5 + 6 + 3 + 15},
		// Opus 5.5 reads at $0.20 (0.05×): 4 + 2M×1.25×4 + 1M×2×4 + 10M×0.20 + 20
		{"claude-opus-5-5", 4 + 10 + 8 + 2 + 20},
		{"claude-opus-5-6", 4 + 10 + 8 + 2 + 20},
		// Sonnet 5.6 reads at $0.10 (0.05×): 2 + 5 + 4 + 1 + 10
		{"claude-sonnet-5-6", 2 + 5 + 4 + 1 + 10},
		// Fable 5.2 reads at $0.20 (0.025×): 8 + 20 + 16 + 2 + 40
		{"claude-fable-5-2", 8 + 20 + 16 + 2 + 40},
		// Fable 5.1 reads at $0.25 (0.025×): 10 + 25 + 20 + 2.5 + 50
		{"claude-fable-5-1", 10 + 25 + 20 + 2.5 + 50},
	}
	for _, c := range cases {
		p, _ := PriceFor(c.model, nil)
		if got := total.Cost(p); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: Cost = %v, want %v", c.model, got, c.want)
		}
	}
}

func TestCostOfLongPrompts(t *testing.T) {
	haiku, _ := PriceFor("claude-haiku-5-5", nil)
	short := UsageTotal{InputTokens: 1_000_000, CacheReadInputTokens: 1_000_000, OutputTokens: 1_000_000}
	long := short
	long.LongPrompt = true
	if got, want := short.Cost(haiku), 0.10+0.01+0.50; math.Abs(got-want) > 1e-9 {
		t.Errorf("short prompts = %v, want %v", got, want)
	}
	if got, want := long.Cost(haiku), 0.50+0.05+2.50; math.Abs(got-want) > 1e-9 {
		t.Errorf("long prompts = %v, want %v", got, want)
	}
	sonnet, _ := PriceFor("claude-sonnet-5-5", nil)
	if long.Cost(sonnet) != short.Cost(sonnet) {
		t.Error("a model without a long-prompt price charged more for long prompts")
	}
}

// The rows of OpenAI's pricing page, short and long context: input, output,
// cached input, 30-minute cache write.
func TestCostOfOpenAIModels(t *testing.T) {
	for model, rows := range map[string][2][4]float64{
		"gpt-6.3-astra": {{8, 40, 0.40, 10}, {16, 60, 0.80, 20}},
		"gpt-6.2-astra": {{8, 40, 0.40, 10}, {16, 60, 0.80, 20}},
		"gpt-6.2-sol":   {{2, 10, 0.10, 2.50}, {4, 15, 0.20, 5}},
		"gpt-6.1-sol":   {{2, 10, 0.10, 2.50}, {4, 15, 0.20, 5}},
		"gpt-6.1-terra": {{1, 5, 0.05, 1.25}, {2, 7.50, 0.10, 2.50}},
		"gpt-6-astra":   {{10, 50, 1, 12.50}, {20, 75, 2, 25}},
		"gpt-6-sol":     {{2, 10, 0.20, 2.50}, {4, 15, 0.40, 5}},
		"gpt-6-luna":    {{0.10, 0.50, 0.01, 0.125}, {0.20, 0.75, 0.02, 0.25}},
		"gpt-5.6-sol":   {{5, 30, 0.50, 6.25}, {10, 45, 1, 12.50}},
		"gpt-5.6-terra": {{2, 12, 0.20, 2.50}, {4, 18, 0.40, 5}},
		"gpt-5.6-luna":  {{0.20, 1.20, 0.02, 0.25}, {0.40, 1.80, 0.04, 0.50}},
		// No write price on the page: a write is ordinary input.
		"gpt-5.5": {{5, 30, 0.50, 5}, {10, 45, 1, 10}},
	} {
		p, ok := PriceFor(model, nil)
		if !ok || p.LongPromptOver() != 272_000 {
			t.Errorf("%s: priced %v, long prompts over %d", model, ok, p.LongPromptOver())
		}
		for i, row := range rows {
			for j, total := range []UsageTotal{{InputTokens: 1e6}, {OutputTokens: 1e6}, {CacheReadInputTokens: 1e6}, {CacheCreationInputTokens: 1e6}} {
				total.LongPrompt = i == 1
				if got := total.Cost(p); math.Abs(got-row[j]) > 1e-9 {
					t.Errorf("%s: %+v costs %v, want %v", model, total, got, row[j])
				}
			}
		}
	}
}

// The rows of Google's pricing page: input, output, cached input.
func TestCostOfGeminiModels(t *testing.T) {
	for model, row := range map[string][3]float64{
		"gemini-4-carbon":   {4, 20, 0.20},
		"gemini-4-neon":     {3, 15, 0.15},
		"gemini-4-hydrogen": {1.50, 7.50, 0.075},
		"gemini-helium":     {1.50, 7.50, 0.075},
	} {
		p, ok := PriceFor(model, nil)
		if !ok || p.LongPrompt != nil {
			t.Errorf("%s: priced %v, %+v", model, ok, p)
		}
		for i, total := range []UsageTotal{{InputTokens: 1e6}, {OutputTokens: 1e6}, {CacheReadInputTokens: 1e6}} {
			if got := total.Cost(p); math.Abs(got-row[i]) > 1e-9 {
				t.Errorf("%s: %+v costs %v, want %v", model, total, got, row[i])
			}
		}
	}
	// Models of the page that are not in the table, and a name that only starts alike.
	for _, model := range []string{"gemini-3.8-flash", "gemini-3.1-pro-preview", "gemini-4-live", "gemini-4-neon-next"} {
		if p, ok := PriceFor(model, nil); ok {
			t.Errorf("%s is priced as %+v", model, p)
		}
	}
}

// The config's price format: the keys it always had, and the later ones.
func TestModelPriceJSON(t *testing.T) {
	var p ModelPrice
	if err := json.Unmarshal([]byte(`{"input":1,"output":2,"cacheRead":0.5,"longPrompt":{"input":3,"output":4}}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.LongPromptOver() != 100_000 || p.CacheWrite != nil || *p.CacheRead != 0.5 || p.LongPrompt.Input != 3 {
		t.Errorf("price = %+v", p)
	}
	if out, _ := json.Marshal(p); string(out) != `{"input":1,"output":2,"cacheRead":0.5,"longPrompt":{"input":3,"output":4}}` {
		t.Errorf("written back as %s", out)
	}
	if err := json.Unmarshal([]byte(`{"cacheWrite":1,"longPromptTokens":272000}`), &p); err != nil || *p.CacheWrite != 1 || p.LongPromptOver() != 272_000 {
		t.Errorf("price = %+v, %v", p, err)
	}
}

func TestValidUsageGroup(t *testing.T) {
	for _, g := range []string{"", "session", "model", "day"} {
		if !ValidUsageGroup(g) {
			t.Errorf("%q refused", g)
		}
	}
	if ValidUsageGroup("week") {
		t.Error("week accepted")
	}
}
