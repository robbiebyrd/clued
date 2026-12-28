package session

import (
	"regexp"
	"sort"
	"strings"
)

// The groupings UsageQuery.GroupBy accepts.
const (
	UsageBySession = "session"
	UsageByModel   = "model"
	UsageByDay     = "day"
)

// UsageQuery totals the token usage the usage enricher recorded on the
// account's assistant transcript lines (enrichments.usage). Claude Code writes
// one line per content block of a message and repeats the message's usage on
// each, so the lines of one message (session id and message id) count once,
// with the largest value of each counter. GroupBy is UsageBySession (also
// the meaning of an empty GroupBy), UsageByModel or UsageByDay. Since and
// Until are inclusive days (YYYY-MM-DD, UTC) compared with the usage's day;
// empty SessionIDs, Since and Until mean no filter.
type UsageQuery struct {
	AccountID  string   `json:"-"`
	GroupBy    string   `json:"groupBy"`
	SessionIDs []string `json:"sessionIds"`
	Since      string   `json:"since"`
	Until      string   `json:"until"`
	// LongPromptTokens, when positive, splits each group and model by
	// whether a message's prompt (its context tokens) is over it.
	LongPromptTokens int64 `json:"longPromptTokens"`
}

// ValidUsageGroup reports whether g is a grouping UsageQuery accepts.
func ValidUsageGroup(g string) bool {
	return g == "" || g == UsageBySession || g == UsageByModel || g == UsageByDay
}

// UsageTotal is the usage of one group and model: Key is the session id, the
// model or the day the query grouped by (the model again when grouped by
// model). Messages counts distinct messages; PeakContextTokens is the largest
// input context (input plus cache tokens) of one of them.
type UsageTotal struct {
	Key                      string `json:"key"`
	Model                    string `json:"model"`
	Messages                 int64  `json:"messages"`
	InputTokens              int64  `json:"input_tokens"`
	CacheCreationInputTokens int64  `json:"cache_creation_input_tokens"`
	CacheCreation1hTokens    int64  `json:"cache_creation_1h_tokens"`
	CacheReadInputTokens     int64  `json:"cache_read_input_tokens"`
	OutputTokens             int64  `json:"output_tokens"`
	PeakContextTokens        int64  `json:"peak_context_tokens"`
	// LongPrompt marks the messages whose prompt is over the query's
	// LongPromptTokens.
	LongPrompt bool `json:"long_prompt"`
}

// Add folds the counters of o into t: sums, and the larger peak.
func (t *UsageTotal) Add(o UsageTotal) {
	t.Messages += o.Messages
	t.InputTokens += o.InputTokens
	t.CacheCreationInputTokens += o.CacheCreationInputTokens
	t.CacheCreation1hTokens += o.CacheCreation1hTokens
	t.CacheReadInputTokens += o.CacheReadInputTokens
	t.OutputTokens += o.OutputTokens
	t.PeakContextTokens = max(t.PeakContextTokens, o.PeakContextTokens)
}

// SortUsage orders totals by key, then model, short prompts first: the
// order both stores return.
func SortUsage(totals []UsageTotal) {
	sort.Slice(totals, func(i, j int) bool {
		if totals[i].Key != totals[j].Key {
			return totals[i].Key < totals[j].Key
		}
		if totals[i].Model != totals[j].Model {
			return totals[i].Model < totals[j].Model
		}
		return !totals[i].LongPrompt && totals[j].LongPrompt
	})
}

// LongPromptTokens is the prompt size above which a model with a
// LongPrompt price charges it, unless the price names another size: Claude
// Haiku 5.5 prices a request whose prompt (input, cache writes and cache
// reads) is over 100,000 tokens higher.
const LongPromptTokens = 100_000

// ModelPrice is what a model costs in US dollars per million tokens. Cache
// writes cost CacheWrite, or 1.25 times the input price when it is unset, as
// on the Anthropic API and for OpenAI's GPT-5.6 and later; Anthropic's
// one-hour writes cost 2 times the input price. Cache reads cost CacheRead,
// or 0.1 times the input price when it is unset. LongPrompt, when set, is
// the price of a message whose prompt is over LongPromptTokens, or over the
// package's LongPromptTokens when that is 0.
type ModelPrice struct {
	Input            float64     `json:"input"`
	Output           float64     `json:"output"`
	CacheRead        *float64    `json:"cacheRead,omitempty"`
	CacheWrite       *float64    `json:"cacheWrite,omitempty"`
	LongPrompt       *ModelPrice `json:"longPrompt,omitempty"`
	LongPromptTokens int64       `json:"longPromptTokens,omitempty"`
}

// LongPromptOver is the prompt size above which LongPrompt applies.
func (p ModelPrice) LongPromptOver() int64 {
	if p.LongPromptTokens > 0 {
		return p.LongPromptTokens
	}
	return LongPromptTokens
}

func usd(v float64) *float64 { return &v }

// openAIPrice is the price of an OpenAI model from GPT-5.6 on: a request
// with over 272,000 input tokens, cached ones included, costs twice as much
// for input and cache and 1.5 times as much for output.
func openAIPrice(input, output, cacheRead float64) ModelPrice {
	return ModelPrice{Input: input, Output: output, CacheRead: usd(cacheRead), LongPromptTokens: 272_000,
		LongPrompt: &ModelPrice{Input: 2 * input, Output: 1.5 * output, CacheRead: usd(2 * cacheRead)}}
}

// DefaultModelPrices are the list prices on Anthropic's pricing page
// (platform.claude.com/docs/en/about-claude/pricing, read 2026-12-23) and
// OpenAI's (developers.openai.com/api/docs/pricing, read 2026-12-23), and
// for Gemini on Google's (aistudio.google.com/docs/pricing, read 2026-12-28), by
// model id. An entry matches that id and its dated or platform forms
// (claude-opus-4-1-20250805, claude-haiku-4-5@20251001, Bedrock and
// Vertex ids; see NormalizeModelID), never a newer model whose id merely
// starts with it: those have no estimated cost until
// the config's modelPrices (Config.ModelPrices) names them. Batch, fast-mode
// and regional (Anthropic's inference_geo) prices are not applied.
//
// The OpenAI models are the ones Codex 0.179 lists. OpenAI bills a cache
// write kept for 12 hours at 2.5 times the input price, but Codex does not
// record how long a write is kept, so all are priced as its default, 30
// minutes.
//
// The Gemini models are the ones with one Standard price for text that has no
// end date on the page. The cached price is the one of implicit caching. A
// cache write is free until 2027-01-12 and then costs 1.25 times the input
// price, the default here; the Gemini API reviewer reports no writes.
var DefaultModelPrices = map[string]ModelPrice{
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheRead: usd(0.20)},
	"claude-mythos-5-2": {Input: 8, Output: 40, CacheRead: usd(0.20)},
	"claude-fable-5-1":  {Input: 10, Output: 50, CacheRead: usd(0.25)},
	"claude-mythos-5-1": {Input: 10, Output: 50, CacheRead: usd(0.25)},
	"claude-fable-5":    {Input: 10, Output: 50},
	"claude-mythos-5":   {Input: 10, Output: 50},
	"claude-opus-5-6":   {Input: 4, Output: 20, CacheRead: usd(0.20)},
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheRead: usd(0.20)},
	"claude-opus-5":     {Input: 5, Output: 25},
	"claude-opus-4-8":   {Input: 5, Output: 25},
	"claude-opus-4-7":   {Input: 5, Output: 25},
	"claude-opus-4-6":   {Input: 5, Output: 25},
	"claude-opus-4-5":   {Input: 5, Output: 25},
	"claude-opus-4-1":   {Input: 15, Output: 75},
	"claude-opus-4":     {Input: 15, Output: 75},
	"claude-sonnet-5-6": {Input: 2, Output: 10, CacheRead: usd(0.10)},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheRead: usd(0.10)},
	"claude-sonnet-5":   {Input: 2, Output: 10},
	"claude-sonnet-4-6": {Input: 3, Output: 15},
	"claude-sonnet-4-5": {Input: 3, Output: 15},
	"claude-sonnet-4":   {Input: 3, Output: 15},
	"claude-haiku-5-5":  {Input: 0.10, Output: 0.50, LongPrompt: &ModelPrice{Input: 0.50, Output: 2.50}},
	"claude-haiku-4-5":  {Input: 1, Output: 5},
	// No longer on the page; the price it had there on 2026-10-14.
	"claude-3-5-haiku": {Input: 0.80, Output: 4},

	"gpt-6.3-astra": openAIPrice(8, 40, 0.40),
	"gpt-6.2-astra": openAIPrice(8, 40, 0.40),
	"gpt-6.2-sol":   openAIPrice(2, 10, 0.10),
	"gpt-6.1-sol":   openAIPrice(2, 10, 0.10),
	"gpt-6.1-terra": openAIPrice(1, 5, 0.05),
	"gpt-6-astra":   openAIPrice(10, 50, 1),
	"gpt-6-sol":     openAIPrice(2, 10, 0.20),
	"gpt-6-luna":    openAIPrice(0.10, 0.50, 0.01),
	"gpt-5.6-sol":   openAIPrice(5, 30, 0.50),
	"gpt-5.6-terra": openAIPrice(2, 12, 0.20),
	"gpt-5.6-luna":  openAIPrice(0.20, 1.20, 0.02),
	// Before GPT-5.6 a cache write costs what other input does.
	"gpt-5.5": {Input: 5, Output: 30, CacheRead: usd(0.50), CacheWrite: usd(5), LongPromptTokens: 272_000,
		LongPrompt: &ModelPrice{Input: 10, Output: 45, CacheRead: usd(1), CacheWrite: usd(10)}},

	"gemini-4-carbon":   {Input: 4, Output: 20, CacheRead: usd(0.20)},
	"gemini-4-neon":     {Input: 3, Output: 15, CacheRead: usd(0.15)},
	"gemini-4-hydrogen": {Input: 1.50, Output: 7.50, CacheRead: usd(0.075)},
	"gemini-helium":     {Input: 1.50, Output: 7.50, CacheRead: usd(0.075)},
}

// modelSuffix is one trailing decoration of a platform model id: a context
// tag ([1m]), a Vertex snapshot (@20251001), a dated snapshot
// (-20250805) or a Bedrock version (-v1:0, -v2, :0).
var modelSuffix = regexp.MustCompile(`(\[[^\]]*\]|@\d{8}|-\d{8}|-v\d+(:\d+)?|:\d+)$`)

// openAISnapshot is the date of an OpenAI snapshot id (gpt-5.5-2026-04-23).
var openAISnapshot = regexp.MustCompile(`^(gpt-.+)-\d{4}-\d{2}-\d{2}$`)

// NormalizeModelID maps a model id as the Anthropic API, Amazon Bedrock or
// Google Vertex AI reports it to the plain model id the price table uses:
// lower case, without a Bedrock ARN, region or "anthropic." prefix
// (arn:…/us.anthropic.claude-…, global.anthropic.claude-…), a Vertex
// publisher path (publishers/anthropic/models/claude-…), or trailing
// snapshot, version and context tags (-20250805, @20250805, -v1:0, [1m]).
// "us.anthropic.claude-opus-4-1-20250805-v1:0" and
// "claude-opus-4-1@20250805" are both "claude-opus-4-1". An id without
// "claude-" is returned trimmed and lower-cased, an OpenAI one (gpt-…) also
// without the date of its snapshot.
func NormalizeModelID(model string) string {
	id := strings.ToLower(strings.TrimSpace(model))
	i := strings.Index(id, "claude-")
	if i < 0 {
		return openAISnapshot.ReplaceAllString(id, "$1")
	}
	id = id[i:]
	for {
		next := modelSuffix.ReplaceAllString(id, "")
		if next == id {
			return id
		}
		id = next
	}
}

// PriceFor finds the price of model: the longest prefix of it, or of its
// NormalizeModelID form, named in overrides, else the built-in entry for
// its normalized id (see DefaultModelPrices). ok is false when neither
// names it.
func PriceFor(model string, overrides map[string]ModelPrice) (price ModelPrice, ok bool) {
	norm := NormalizeModelID(model)
	best := -1
	for prefix, p := range overrides {
		if (strings.HasPrefix(model, prefix) || strings.HasPrefix(norm, prefix)) && len(prefix) > best {
			best, price = len(prefix), p
		}
	}
	if best >= 0 {
		return price, true
	}
	price, ok = DefaultModelPrices[norm]
	return price, ok
}

// Cost is the estimated price in US dollars of the tokens of t at p, at
// p.LongPrompt when t holds messages with long prompts and p has one. The
// input, cache write and cache read counters must not overlap, as in Claude
// Code's usage; OpenAI's input_tokens includes the other two.
func (t UsageTotal) Cost(p ModelPrice) float64 {
	if t.LongPrompt && p.LongPrompt != nil {
		p = *p.LongPrompt
	}
	cacheRead := 0.1 * p.Input
	if p.CacheRead != nil {
		cacheRead = *p.CacheRead
	}
	cacheWrite := 1.25 * p.Input
	if p.CacheWrite != nil {
		cacheWrite = *p.CacheWrite
	}
	fiveMinute := max(t.CacheCreationInputTokens-t.CacheCreation1hTokens, 0)
	input := float64(t.InputTokens) + 2*float64(t.CacheCreation1hTokens)
	return (input*p.Input + float64(fiveMinute)*cacheWrite + float64(t.CacheReadInputTokens)*cacheRead + float64(t.OutputTokens)*p.Output) / 1e6
}
