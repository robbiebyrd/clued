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
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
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

// codexLine is a stored line of a rollout.
func codexLine(t *testing.T, typ, payload string) session.Doc {
	t.Helper()
	line := map[string]any{"type": typ, "timestamp": "2026-01-15T23:30:00.000Z"}
	var p map[string]any
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		t.Fatal(err)
	}
	line["payload"] = p
	return session.Doc{"agent": session.AgentCodex, "session_id": "t-1", "account_id": "acc", "seq": 9, "line": line}
}

const codexTokens = `"model":"gpt-6","usage":{"input_tokens":1000,"cached_input_tokens":600,"cache_write_input_tokens":100,` +
	`"output_tokens":50,"reasoning_output_tokens":20,"total_tokens":1050},"thread_token_usage":{"input_tokens":9000,"output_tokens":900}`

func TestUsageOfACodexRequest(t *testing.T) {
	want := UsageResult{Model: "gpt-6", MessageID: "resp_1", Day: "2026-01-15", InputTokens: 300, CacheCreationInputTokens: 100,
		CacheReadInputTokens: 600, OutputTokens: 50, ContextTokens: 1000}
	if got := enrichOf(t, Usage, codexLine(t, "token_usage_record", `{"thread_id":"t-1","response_id":"resp_1",`+codexTokens+`}`)); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	want.MessageID = "seq:9"
	if got := enrichOf(t, Usage, codexLine(t, "token_usage_record", `{"thread_id":"t-1",`+codexTokens+`}`)); got != want {
		t.Errorf("without a response id: got %+v, want %+v", got, want)
	}
	if Usage.Matches(codexLine(t, "turn_context", `{"model":"gpt-6"}`)) {
		t.Error("a line without usage is matched")
	}
}

// TestUsageOfAnotherThread: a fork made by copying holds its parent's
// records, which are counted in the parent's session.
func TestUsageOfAnotherThread(t *testing.T) {
	if Usage.Matches(codexLine(t, "token_usage_record", `{"thread_id":"t-0","response_id":"resp_1",`+codexTokens+`}`)) {
		t.Error("the usage of another thread is matched")
	}
}

// injectedMessage has a part Codex added, longer than is searched, and what
// the person wrote.
func injectedMessage(t *testing.T, added, written string) session.Doc {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"type": "message", "role": "user",
		"content": []any{map[string]any{"type": "input_text", "text": added}, map[string]any{"type": "input_text", "text": written}},
		"internal_chat_message_metadata_passthrough": map[string]any{"content_item_kinds": []any{"agents_md.instructions", "user.text"}}})
	if err != nil {
		t.Fatal(err)
	}
	return codexLine(t, "response_item", string(payload))
}

func TestSearchTextOfInjectedParts(t *testing.T) {
	added, written := strings.Repeat("rule ", 1000), strings.TrimSpace(strings.Repeat("wish ", 1000))
	if got, want := enrichOf(t, SearchText, injectedMessage(t, added, written)), added[:agentline.InjectedSearchChars]+"\n"+written; got != want {
		t.Errorf("%d bytes are searched, want %d", len(got.(string)), len(want))
	}
}

func TestEmbeddingSkipsInjectedText(t *testing.T) {
	const added, written = "Use tabs in this repository, never spaces.", "Please page the session store."
	if got, ok := EmbedText(injectedMessage(t, added, written)); !ok || got != written {
		t.Errorf("embedded %q, want only what the person wrote", got)
	}
	reply := codexLine(t, "response_item", `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"The store is paged now."}]}`)
	if got, ok := EmbedText(reply); !ok || got != "The store is paged now." {
		t.Errorf("embedded %q, want the reply", got)
	}
	for name, d := range map[string]session.Doc{
		"instructions":             codexLine(t, "response_item", `{"type":"message","role":"developer","content":[{"type":"input_text","text":"`+added+`"}]}`),
		"a message between agents": codexLine(t, "response_item", `{"type":"agent_message","author":"/root/a","content":[{"type":"input_text","text":"`+added+`"}]}`),
		"a call":                   codexLine(t, "response_item", `{"type":"function_call","call_id":"c","name":"exec_command","arguments":"{\"cmd\":\"go test ./...\"}"}`),
		"a thought":                codexLine(t, "response_item", `{"type":"reasoning","summary":[{"type":"summary_text","text":"`+added+`"}]}`),
	} {
		if got, ok := EmbedText(d); ok || got != "" {
			t.Errorf("%s: embedded %q", name, got)
		}
	}
	summary := map[string]any{"type": "user", "isCompactSummary": true, "message": map[string]any{"role": "user", "content": "The store was paged."}}
	if got, ok := EmbedText(session.Doc{"line": summary}); !ok || got != "The store was paged." {
		t.Errorf("embedded %q, want Claude Code's compaction summary", got)
	}
}

func TestModelOfACodexLine(t *testing.T) {
	want := ModelResult{Model: "gpt-6", Source: ModelSourceLine}
	if got := enrichOf(t, Model, codexLine(t, "turn_context", `{"turn_id":"turn-1","cwd":"/work/shop","model":"gpt-6"}`)); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// Any other line takes it from the store, as Claude Code's do.
	st := memsession.New()
	if err := st.UpsertTranscriptLines(context.Background(), []session.TranscriptLine{modelLine("t-1", 0, "assistant", "a-model")}); err != nil {
		t.Fatal(err)
	}
	got, err := Model.Enrich(context.Background(), codexLine(t, "response_item", `{"type":"message","role":"assistant","content":"hi"}`), st)
	if want := (ModelResult{Model: "a-model", Source: ModelSourceCarried}); err != nil || got != want {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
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
