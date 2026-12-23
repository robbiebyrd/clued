package sessionevents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// TestPagesAndExcerptsAgree compares the excerpt of the neutral record with
// that of Claude Code's line it replaces, on the synthetic lines of story
// 0290-spf. The pages are compared in package render.
func TestPagesAndExcerptsAgree(t *testing.T) {
	var lines []string
	golden := filepath.Join("..", "transcriptgolden", "testdata", "session")
	for _, file := range []string{
		filepath.Join(golden, "main.jsonl"),
		filepath.Join(golden, "subagents", "agent-review.jsonl"),
		filepath.Join("..", "agents", "claudecode", "testdata", "extra.jsonl"),
	} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, strings.Split(strings.TrimSpace(string(raw)), "\n")...)
	}
	lines = append(lines,
		`{"raw": "not JSON at all"}`,
		`{"type": "note", "text": "a text of the line itself"}`,
		`{"type": "note", "content": [{"type": "text", "text": "a list"}, {"type": "text", "text": "of the line itself"}]}`,
		`{"type": "user", "content": [{"type": "text", "text": "a list and an empty message"}], "message": {"role": "user", "content": []}}`,
		`{"type": "user", "isMeta": true, "message": {"role": "user", "content": "said by the harness"}}`,
		`{"type": "user", "message": {"role": "user", "content": "  two  spaces and a newline\n"}}`,
		`not JSON`, `"a bare string"`, `[]`)
	texts := 0
	for i, text := range lines {
		line := lineMap(tail.DecodeLine(text))
		got, want := excerptText("", i, line), oldLineText(line)
		if got != want {
			t.Errorf("line %d %.80s\n got  %q\n want %q", i, text, got, want)
		}
		if want != "" {
			texts++
		}
	}
	if texts == 0 {
		t.Error("no line has a text")
	}
}

func oldLineText(line map[string]any) string {
	var parts []string
	add := func(s string) {
		if s != "" {
			parts = append(parts, s)
		}
	}
	var blocks func(v any)
	blocks = func(v any) {
		switch c := v.(type) {
		case string:
			add(c)
		case []any:
			for _, b := range c {
				m, ok := b.(map[string]any)
				if !ok {
					continue
				}
				for _, k := range []string{"text", "thinking"} {
					if s, ok := m[k].(string); ok {
						add(s)
					}
				}
				if name, ok := m["name"].(string); ok {
					in, _ := json.Marshal(m["input"])
					add(name + " " + string(in))
				}
				if rc, ok := m["content"]; ok {
					blocks(rc)
				}
			}
		}
	}
	if msg, ok := line["message"].(map[string]any); ok {
		blocks(msg["content"])
	}
	for _, k := range []string{"content", "text", "summary", "raw"} {
		if len(parts) > 0 {
			break
		}
		blocks(line[k])
	}
	return strings.Join(parts, " ")
}
