package enrichers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// claudeCodeLines are the synthetic Claude Code lines of story 0290-spf,
// main file and subagent file, and those of the adapter's own tests, as
// stored documents.
func claudeCodeLines(t *testing.T) []session.Doc {
	t.Helper()
	golden := filepath.Join("..", "transcriptgolden", "testdata", "session")
	var out []session.Doc
	for _, file := range []string{
		filepath.Join(golden, "main.jsonl"),
		filepath.Join(golden, "subagents", "agent-review.jsonl"),
		filepath.Join("..", "agents", "claudecode", "testdata", "extra.jsonl"),
	} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for seq, text := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			out = append(out, session.Doc{"session_id": "s1", "account_id": "acc", "seq": seq, "line": tail.DecodeLine(text),
				"created_at": time.Date(2026, 1, 20, 8, 0, 0, 0, time.UTC)})
		}
	}
	return out
}

// TestNewReadersAgree gives every Claude Code line to the readers before
// story 0294-a8a, which are below, and to those that read its record. It
// goes with them; the goldens of session/transcriptgolden stay.
func TestNewReadersAgree(t *testing.T) {
	enriched := func(e session.Enricher) func(session.Doc) any {
		return func(d session.Doc) any {
			if !e.Matches(d) {
				return "no match"
			}
			v, err := e.Enrich(context.Background(), d, nil)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	embedded := func(read func(session.Doc) (string, bool)) func(session.Doc) any {
		return func(d session.Doc) any {
			if text, ok := read(d); ok {
				return text
			}
			return "no match"
		}
	}
	lines := claudeCodeLines(t)
	for _, reader := range []struct {
		name     string
		old, new func(session.Doc) any
	}{
		{"model", func(d session.Doc) any {
			if model := session.LineModel(d); model != "" {
				return ModelResult{Model: model, Source: ModelSourceLine}
			}
			return ModelResult{Source: ModelSourceUnknown}
		}, enriched(Model)},
		{"usage", oldUsage, enriched(Usage)},
		{"search-text", func(d session.Doc) any { return truncateUTF8(redactSecrets(session.LineText(d)), searchTextLimit) }, enriched(SearchText)},
		{"line text", func(d session.Doc) any { return session.LineText(d) }, func(d session.Doc) any { return agentline.LineText(agentline.OfDoc(d)) }},
		{"embedding", embedded(oldEmbedText), embedded(EmbedText)},
	} {
		results := map[string]bool{}
		for _, d := range lines {
			want, got := fmt.Sprintf("%+v", reader.old(d)), fmt.Sprintf("%+v", reader.new(d))
			results[want] = true
			if got != want {
				raw, _ := json.Marshal(d["line"])
				t.Errorf("%s\n line %s\n new  %s\n old  %s", reader.name, raw, got, want)
			}
		}
		if len(results) < 3 {
			t.Errorf("%s: the lines give only %d results, so little was compared", reader.name, len(results))
		}
	}
}

func oldUsage(doc session.Doc) any {
	msg := doc.Message()
	model, _ := msg.String("model")
	usage := msg.Map("usage")
	if doc.Line()["type"] != "assistant" || usage == nil || model == "<synthetic>" {
		return "no match"
	}
	r := UsageResult{
		Model:                    model,
		InputTokens:              count(usage["input_tokens"]),
		CacheCreationInputTokens: count(usage["cache_creation_input_tokens"]),
		CacheCreation1hTokens:    count(usage.Map("cache_creation")["ephemeral_1h_input_tokens"]),
		CacheReadInputTokens:     count(usage["cache_read_input_tokens"]),
		OutputTokens:             count(usage["output_tokens"]),
		Day:                      doc["created_at"].(time.Time).Format(time.DateOnly),
	}
	r.ContextTokens = r.InputTokens + r.CacheCreationInputTokens + r.CacheReadInputTokens
	if r.MessageID, _ = msg.String("id"); r.MessageID == "" {
		r.MessageID = fmt.Sprintf("seq:%v", doc["seq"])
	}
	if s, ok := doc.Line().String("timestamp"); ok {
		if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
			r.Day = at.UTC().Format(time.DateOnly)
		}
	}
	return r
}

func oldEmbedText(doc session.Doc) (string, bool) {
	line := doc.Line()
	lineType, _ := line.String("type")
	role, _ := doc.Message().String("role")
	if (lineType != "user" && lineType != "assistant") || role != lineType {
		return "", false
	}
	if meta, _ := line["isMeta"].(bool); meta {
		return "", false
	}
	if text, ok := doc.Message().String("content"); ok {
		text = strings.TrimSpace(text)
		return text, text != ""
	}
	var parts []string
	for _, b := range doc.Content() {
		if kind, _ := b.String("type"); kind == "text" {
			if s, _ := b.String("text"); strings.TrimSpace(s) != "" {
				parts = append(parts, strings.TrimSpace(s))
			}
		}
	}
	text := strings.Join(parts, "\n")
	return text, text != ""
}

// TestUnusedEnrichersSkipOtherAgents: the enrichers whose results nobody
// uses read Claude Code's line only.
func TestUnusedEnrichersSkipOtherAgents(t *testing.T) {
	assistant := map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": "hi"}}
	attachment := map[string]any{"type": "attachment", "attachment": map[string]any{"type": "file"}}
	for _, tc := range []struct {
		enricher session.Enricher
		line     map[string]any
	}{
		{AttachmentExtractor, attachment},
		{CodeLanguageDetector, assistant},
		{HookLinker, assistant},
		{LineClassifier, assistant},
		{MessageStats, assistant},
		{SkillDetector, assistant},
		{ThinkingStats, assistant},
		{ToolUseSummary, assistant},
	} {
		if !tc.enricher.Matches(session.Doc{"line": tc.line}) || !tc.enricher.Matches(session.Doc{"line": tc.line, "agent": session.AgentClaudeCode}) {
			t.Errorf("%s does not match a line of Claude Code", tc.enricher.Name)
		}
		if tc.enricher.Matches(session.Doc{"line": tc.line, "agent": session.AgentCodex}) {
			t.Errorf("%s matches a line of Codex", tc.enricher.Name)
		}
	}
	if ThinkingStats.Matches(session.Doc{"line": attachment}) || AttachmentExtractor.Matches(session.Doc{"line": assistant}) {
		t.Error("a type of line is matched that was not before")
	}
}
