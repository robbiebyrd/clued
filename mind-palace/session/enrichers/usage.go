package enrichers

import (
	"context"
	"fmt"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// Usage records the token usage of one request with its model, its message id
// (the provider's id of the response) and its day, for the usage totals.
// Claude Code repeats a message's usage on every line of the message, so the
// totals count each message id once; Codex writes a line for each request. A
// line without a message id stands for itself (message id "seq:<seq>").
// Lines Claude Code makes up itself (model "<synthetic>") have no usage, and
// one that names another thread is skipped: a copied fork holds its parent's.
var Usage = session.Enricher{
	Name:       "usage",
	Collection: "transcript_lines",
	Enabled:    true,
	Matches: func(doc session.Doc) bool {
		r := agentline.OfDoc(doc)
		own, _ := doc.String("session_id")
		return requestMetrics(r) != nil && (r.ThreadID == "" || r.ThreadID == own)
	},
	Enrich: enrichUsage,
}

func init() { session.Register(Usage) }

// UsageResult is what the usage enricher stores.
type UsageResult struct {
	Model                    string `json:"model" bson:"model"`
	MessageID                string `json:"message_id" bson:"message_id"`
	Day                      string `json:"day" bson:"day"`
	InputTokens              int64  `json:"input_tokens" bson:"input_tokens"`
	CacheCreationInputTokens int64  `json:"cache_creation_input_tokens" bson:"cache_creation_input_tokens"`
	CacheCreation1hTokens    int64  `json:"cache_creation_1h_tokens" bson:"cache_creation_1h_tokens"`
	CacheReadInputTokens     int64  `json:"cache_read_input_tokens" bson:"cache_read_input_tokens"`
	OutputTokens             int64  `json:"output_tokens" bson:"output_tokens"`
	ContextTokens            int64  `json:"context_tokens" bson:"context_tokens"`
}

// requestMetrics is the usage the line reports, nil when it reports none.
func requestMetrics(r agentline.Record) *record.Metrics {
	for _, e := range r.Events {
		if e.Step != nil && e.Step.Metrics != nil {
			return e.Step.Metrics
		}
	}
	return nil
}

func enrichUsage(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
	line := agentline.OfDoc(doc)
	m := requestMetrics(line)
	r := UsageResult{
		Model:     line.Model,
		MessageID: m.ResponseID,
		Day:       usageDay(line.Timestamp, doc),
		// The input of the metrics includes the cached tokens.
		InputTokens:              m.InputTokens - m.CacheReadTokens - m.CacheWriteTokens,
		CacheCreationInputTokens: m.CacheWriteTokens,
		CacheCreation1hTokens:    m.Extensions.Facts().CacheWrite1hTokens,
		CacheReadInputTokens:     m.CacheReadTokens,
		OutputTokens:             m.OutputTokens,
		ContextTokens:            m.InputTokens,
	}
	if r.MessageID == "" {
		r.MessageID = fmt.Sprintf("seq:%v", doc["seq"])
	}
	return r, nil
}

// usageDay is the UTC day of the line's timestamp, else of when the line was
// stored.
func usageDay(timestamp string, doc session.Doc) string {
	if at, err := time.Parse(time.RFC3339Nano, timestamp); err == nil {
		return at.UTC().Format(time.DateOnly)
	}
	if at, ok := doc["created_at"].(time.Time); ok {
		return at.UTC().Format(time.DateOnly)
	}
	return ""
}

// count reads a token counter of any numeric type the stores decode; anything
// else, and a negative number, is 0.
func count(v any) int64 {
	var n int64
	switch x := v.(type) {
	case int:
		n = int64(x)
	case int32:
		n = int64(x)
	case int64:
		n = x
	case float64:
		n = int64(x)
	}
	return max(n, 0)
}
