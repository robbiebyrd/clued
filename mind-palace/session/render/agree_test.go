package render

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// claudeLines are the synthetic lines of story 0290-spf by file, as a store
// returns them.
func claudeLines(t *testing.T) map[string][]session.Doc {
	t.Helper()
	golden := filepath.Join("..", "transcriptgolden", "testdata", "session")
	files := map[string][]session.Doc{}
	for _, file := range []string{
		filepath.Join(golden, "main.jsonl"),
		filepath.Join(golden, "subagents", "agent-review.jsonl"),
		filepath.Join("..", "agents", "claudecode", "testdata", "extra.jsonl"),
	} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for i, text := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			files[file] = append(files[file], session.Doc{"seq": i, "line": tail.DecodeLine(text)})
		}
	}
	return files
}

// TestPagesAndExcerptsAgree compares the page of the neutral record with
// that of Claude Code's line it replaces. The excerpts are compared in
// package sessionevents.
func TestPagesAndExcerptsAgree(t *testing.T) {
	shown, hidden := 0, map[string]bool{"meta-result": false, "meta-text-and-result": false}
	for file, lines := range claudeLines(t) {
		for i, l := range lines {
			got, want := Build(Input{Session: session.Doc{}, Lines: []session.Doc{l}}).Turns, oldTurns([]session.Doc{l})
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s line %d:\n got  %+v\n want %+v", file, i, got, want)
			}
			name, _ := l.Line().String("uuid")
			if _, ok := hidden[name]; ok {
				hidden[name] = len(got) == 0
			}
			shown += len(want)
		}
		if got, want := Build(Input{Session: session.Doc{}, Lines: lines}).Turns, oldTurns(lines); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the turns of the whole file differ", file)
		}
	}
	for name, ok := range hidden {
		if !ok {
			t.Errorf("the line %s is missing or shown", name)
		}
	}
	if shown == 0 {
		t.Error("no line is shown")
	}
}

// oldTurns are the turns of the lines as the reader of Claude Code's lines
// that Build replaces had them.
func oldTurns(lines []session.Doc) []Turn {
	var m Model
	for _, doc := range lines {
		if _, ok := doc["redacted"]; ok {
			m.Redacted = true
		}
		role, entries, at := oldEntriesOf(doc)
		if len(entries) == 0 {
			continue
		}
		// A user line made only of tool results belongs to the assistant's
		// turn that called the tools.
		if role == "user" && allResults(entries) && len(m.Turns) > 0 && m.Turns[len(m.Turns)-1].Role == "assistant" {
			role = "assistant"
		}
		if n := len(m.Turns); n > 0 && m.Turns[n-1].Role == role {
			m.Turns[n-1].Entries = append(m.Turns[n-1].Entries, entries...)
			continue
		}
		m.Turns = append(m.Turns, Turn{Role: role, Time: at, Entries: entries})
	}
	return m.Turns
}

func oldEntriesOf(doc session.Doc) (role string, entries []Entry, at string) {
	line := doc.Line()
	typ := str(line, "type")
	if typ != "user" && typ != "assistant" {
		return "", nil, ""
	}
	if meta, _ := line["isMeta"].(bool); meta {
		return "", nil, ""
	}
	role = str(doc.Message(), "role")
	if role == "" {
		role = typ
	}
	at = when(line["timestamp"])
	if c, ok := doc.Message()["content"].(string); ok && strings.TrimSpace(c) != "" {
		entries = append(entries, Entry{Kind: Text, Body: strings.TrimSpace(c)})
	}
	for _, b := range doc.Content() {
		switch str(b, "type") {
		case "text":
			if t := strings.TrimSpace(str(b, "text")); t != "" {
				entries = append(entries, Entry{Kind: Text, Body: t})
			}
		case "tool_use":
			entries = append(entries, Entry{Kind: Tool, Name: str(b, "name"), Summary: oldToolSummary(b["input"])})
		case "tool_result":
			isErr, _ := b["is_error"].(bool)
			body := strings.TrimRight(session.ResultText(b["content"]), "\n")
			entries = append(entries, Entry{Kind: Result, Body: clip(body, resultChars), Error: isErr})
		}
	}
	return role, entries, at
}

func oldToolSummary(input any) string {
	in := session.Doc{}
	if m, ok := input.(map[string]any); ok {
		in = m
	} else if d, ok := input.(session.Doc); ok {
		in = d
	}
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "query", "description", "prompt"} {
		if v := strings.TrimSpace(str(in, k)); v != "" {
			return clip(firstLine(v), 200)
		}
	}
	raw, _ := json.Marshal(input)
	if string(raw) == "null" || string(raw) == "{}" {
		return ""
	}
	return clip(string(raw), 200)
}
