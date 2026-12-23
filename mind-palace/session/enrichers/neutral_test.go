package enrichers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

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

// TestSearchTextOfACutCredential: a text is cut before its credentials are
// masked, and half a credential is not recognised as one.
func TestSearchTextOfACutCredential(t *testing.T) {
	const key, jwt = "sk-TESTFAKE0123456789abcdefghij", "eyJhbGciOiJmYWtlIn0.eyJzdWIiOiJub2JvZHkifQ.c2lnbmF0dXJl"
	const aws = "AKIATESTFAKE01234567"
	for label, secret := range map[string]string{"api-key": key, "aws-key": aws, "jwt": jwt} {
		mask := "[REDACTED:" + label + "]"
		for at := 1; at < len(secret); at++ {
			before := strings.Repeat("é", agentline.InjectedSearchChars-at-1) + " "
			if got, want := enrichOf(t, SearchText, injectedMessage(t, before+secret+" and more", "Go on.")), before+mask+"\nGo on."; got != want {
				t.Fatalf("%s cut after %d characters: the text ends in %q", label, at, tail(got.(string)))
			}
			const written = `\n` // in a part that is JSON or program text
			before = strings.Repeat("é", 1024-at-len(written)) + written
			if got, want := enrichOf(t, SearchText, injectedMessage(t, before+secret+" and more", "Go on.")), before+mask+"\nGo on."; got != want {
				t.Fatalf("%s behind an escape, cut after %d characters: the text ends in %q", label, at, tail(got.(string)))
			}
		}
	}
	// What holds no credential is cut where it always was.
	word := strings.Repeat("a", 2*agentline.InjectedSearchChars)
	if got, want := enrichOf(t, SearchText, injectedMessage(t, word, "Go on.")), word[:agentline.InjectedSearchChars]+"\nGo on."; got != want {
		t.Errorf("a long word gives %d bytes, want %d", len(got.(string)), len(want))
	}
}

func tail(s string) string { return s[max(0, len(s)-80):] }

// TestSearchTextOfAMessageBetweenAgents: what a subagent answered is no
// instruction of the harness, and only this line has it.
func TestSearchTextOfAMessageBetweenAgents(t *testing.T) {
	answer := strings.Repeat("I read the ledger. ", 100) + "The race is in checkoutLedger."
	doc := codexLine(t, "response_item", `{"type":"agent_message","author":"/root/a","content":[{"type":"input_text","text":"`+answer+`"}]}`)
	if got := enrichOf(t, SearchText, doc); got != answer {
		t.Errorf("%d bytes of the answer are searched, want all %d", len(got.(string)), len(answer))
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

// TestSearchTextLeavesOutPictures: a script can print a picture of an MCP
// tool as JSON, and its base64 would leave no room for the words after it.
func TestSearchTextLeavesOutPictures(t *testing.T) {
	bytes := make([]byte, 60<<10)
	for i := range bytes {
		bytes[i] = byte(i * i >> 3)
	}
	data := base64.StdEncoding.EncodeToString(bytes)
	small := base64.StdEncoding.EncodeToString(bytes[:60])
	const sha256Hex = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	output := func(text string) session.Doc {
		payload, err := json.Marshal(map[string]any{"type": "custom_tool_call_output", "call_id": "c", "output": text})
		if err != nil {
			t.Fatal(err)
		}
		return codexLine(t, "response_item", string(payload))
	}
	for name, tc := range map[string][2]string{
		"an MCP picture":      {`[{"type":"image","data":"` + data + `"},{"text":"two pebbles"}]`, `[{"type":"image","data":"…"},{"text":"two pebbles"}]`},
		"a small MCP picture": {`{"data":"` + small + `","mimeType":"image/png"}`, `{"data":"…","mimeType":"image/png"}`},
		"JSON in a text":      {`"{\"data\":\"` + small + `\"} two pebbles"`, `"{\"data\":\"…\"} two pebbles"`},
		"an address":          {`<img src="data:image/png;base64,` + small + `"> two pebbles`, `<img src="data:image/png;base64,…"> two pebbles`},
		"the data alone":      {data + "\ntwo pebbles", "…\ntwo pebbles"},
		// These are words.
		"a short text":              {`{"data":"iVBORw0KGgo"} two pebbles`, `{"data":"iVBORw0KGgo"} two pebbles`},
		"a hash":                    {"sha512 " + strings.Repeat("0123456789abcdef", 32) + " two pebbles", "sha512 " + strings.Repeat("0123456789abcdef", 32) + " two pebbles"},
		"a hash as data":            {`{"data": "` + sha256Hex + `"} two pebbles`, `{"data": "` + sha256Hex + `"} two pebbles`},
		"a longer hash as data":     {`{"data":"` + sha256Hex + sha256Hex + `"} two pebbles`, `{"data":"` + sha256Hex + sha256Hex + `"} two pebbles`},
		"a hash as data, in a text": {`"{\"data\":\"` + strings.ToUpper(sha256Hex) + `\"} two pebbles"`, `"{\"data\":\"` + strings.ToUpper(sha256Hex) + `\"} two pebbles"`},
		"a rule":                    {strings.Repeat("=", 400) + " two pebbles", strings.Repeat("=", 400) + " two pebbles"},
	} {
		if got := enrichOf(t, SearchText, output(tc[0])); got != tc[1] {
			t.Errorf("%s: %d bytes are searched, %.200q, want %q", name, len(got.(string)), got, tc[1])
		}
	}
	// A credential is masked before a part of it can be left out.
	jwt := "eyJhbGciOiJmYWtlIn0." + strings.TrimRight(base64.RawURLEncoding.EncodeToString(bytes[:600]), "=") + ".c2lnbmF0dXJl"
	if got, want := enrichOf(t, SearchText, output("token "+jwt+" two pebbles")), "token [REDACTED:jwt] two pebbles"; got != want {
		t.Errorf("a long token: got %.200q, want %q", got, want)
	}
}

// TestSearchTextOfACodexCallAsWritten: the arguments of a call are JSON, but
// a person searches and reads what the model wrote.
func TestSearchTextOfACodexCallAsWritten(t *testing.T) {
	doc := codexLine(t, "response_item", `{"type":"custom_tool_call","call_id":"c","name":"exec","input":"if (a < b && b > c) text(\"é\")"}`)
	if got, want := enrichOf(t, SearchText, doc), `exec {"input":"if (a < b && b > c) text(\"é\")"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
