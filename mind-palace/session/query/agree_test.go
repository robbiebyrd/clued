package query

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
			files[file] = append(files[file], session.Doc{"session_id": "s", "seq": i, "line": tail.DecodeLine(text),
				"created_at": time.Date(2026, 1, 15, 0, 0, i, 0, time.UTC)})
		}
	}
	return files
}

// TestQueriesAgree compares the readers of the neutral record with those of
// Claude Code's line they replace.
func TestQueriesAgree(t *testing.T) {
	requests, texts := 0, 0
	for file, lines := range claudeLines(t) {
		for i, l := range lines {
			got, gotOK := newestRequest([]session.Doc{l})
			want, wantOK := oldNewestRequest([]session.Doc{l})
			if got != want || gotOK != wantOK {
				t.Errorf("%s line %d: request %+v %v, want %+v %v", file, i, got, gotOK, want, wantOK)
			}
			if wantOK {
				requests++
			}
			text := session.Snippet(session.LineText(l), nil, errorSnippetChars)
			if got := errorText(l); got != text {
				t.Errorf("%s line %d: text %q, want %q", file, i, got, text)
			}
			if text != "" {
				texts++
			}
		}
		newestFirst := slices.Clone(lines)
		slices.Reverse(newestFirst)
		got, gotOK := newestRequest(newestFirst)
		if want, wantOK := oldNewestRequest(newestFirst); got != want || gotOK != wantOK {
			t.Errorf("%s: newest request %+v %v, want %+v %v", file, got, gotOK, want, wantOK)
		}
	}
	if requests == 0 || texts == 0 {
		t.Errorf("the lines have %d requests and %d texts", requests, texts)
	}
}

func oldNewestRequest(lines []session.Doc) (request, bool) {
	for _, d := range lines {
		line := d.Line()
		if side, _ := line["isSidechain"].(bool); side {
			continue
		}
		model := session.LineModel(d)
		usage := line.Map("message").Map("usage")
		if model == "" || usage == nil {
			continue
		}
		total := usageTokens(usage)
		if total == 0 {
			continue
		}
		at := time.Time{}
		if ts, _ := line.String("timestamp"); ts != "" {
			at, _ = time.Parse(time.RFC3339Nano, ts)
		}
		if at.IsZero() {
			at, _ = d["created_at"].(time.Time)
		}
		return request{tokens: total, model: model, at: at}, true
	}
	return request{}, false
}
