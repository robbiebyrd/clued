package claudecode_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// The synthetic lines of story 0290-spf, one for each shape a reader tells
// apart, and here the few the readers do not tell apart but the mapping does.
var fixtureFiles = []string{
	filepath.Join("..", "..", "transcriptgolden", "testdata", "session", "main.jsonl"),
	filepath.Join("..", "..", "transcriptgolden", "testdata", "session", "subagents", "agent-review.jsonl"),
	filepath.Join("testdata", "extra.jsonl"),
}

// fixtureLine is a line as capture decodes it, with its text and its uuid,
// which says what the line is for.
type fixtureLine struct {
	name string
	seq  int
	text string
	line any
}

func fixture(t testing.TB) []fixtureLine {
	t.Helper()
	var out []fixtureLine
	seen := map[string]bool{}
	for _, file := range fixtureFiles {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for i, text := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			l := fixtureLine{seq: i, text: text, line: tail.DecodeLine(text)}
			switch v := l.line.(type) {
			case map[string]any:
				l.name, _ = v["uuid"].(string)
				if raw, ok := v["raw"]; ok {
					l.name = "not JSON: " + raw.(string)
				}
			case string:
				l.name = "a bare JSON string"
			}
			if l.name == "" || seen[l.name] {
				t.Fatalf("%s line %d has no name of its own: %q", file, i, l.name)
			}
			seen[l.name] = true
			out = append(out, l)
		}
	}
	return out
}

// jsonText is v as compact JSON, HTML left as it is.
func jsonText(t testing.TB, v any) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}
