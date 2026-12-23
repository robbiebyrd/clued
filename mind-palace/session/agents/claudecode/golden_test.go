package claudecode_test

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/agentlinetest"
)

var update = flag.Bool("update", false, "rewrite testdata/golden from the adapter's records")

// mappingRows are the rows of the mapping table of design 0041-he5, each
// with the golden that holds the records of its lines.
var mappingRows = []string{
	"assistant", "assistant-synthetic",
	"user", "user-meta", "user-compact-summary", "user-tool-result", "user-mixed", "user-structure-alone",
	"system-compact-boundary", "system-api-error", "system-turn-and-hooks", "system-other",
	"session", "text", "api-request-blob", "other-message", "none",
}

// rowOf is the row a line belongs to, read from the line itself.
func rowOf(line any) string {
	l, _ := line.(map[string]any)
	typ, _ := l["type"].(string)
	msg, _ := l["message"].(map[string]any)
	switch typ {
	case "api-request-blob":
		return typ
	case "assistant":
		if msg["model"] == "<synthetic>" {
			return "assistant-synthetic"
		}
		return typ
	case "system":
		switch l["subtype"] {
		case "compact_boundary":
			return "system-compact-boundary"
		case "api_error":
			return "system-api-error"
		case "turn_duration", "stop_hook_summary":
			return "system-turn-and-hooks"
		}
		return "system-other"
	case "custom-title", "ai-title", "slug", "permission-mode", "mode", "pr-link", "worktree-state":
		return "session"
	case "user":
		blocks, _ := msg["content"].([]any)
		results := 0
		for _, b := range blocks {
			if m, _ := b.(map[string]any); m["type"] == "tool_result" {
				results++
			}
		}
		switch {
		case results > 0 && results == len(blocks):
			return "user-tool-result"
		case results > 0:
			return "user-mixed"
		case l["toolUseResult"] != nil: // no row of the design either
			return "user-structure-alone"
		case msg == nil:
			return textRow(l)
		case l["isMeta"] == true:
			return "user-meta"
		case l["isCompactSummary"] == true:
			return "user-compact-summary"
		}
		return typ
	}
	if msg != nil { // no row of the design: a type it does not know
		return "other-message"
	}
	return textRow(l)
}

// textRow is the row of a line without a message.
func textRow(l map[string]any) string {
	_, content := l["content"].(string)
	_, summary := l["summary"].(string)
	if content || summary {
		return "text"
	}
	return "none"
}

// TestGoldenRecords compares the record of every fixture line with the
// golden of its row (-update accepts the new records).
func TestGoldenRecords(t *testing.T) {
	got := map[string]*strings.Builder{}
	for _, row := range mappingRows {
		got[row] = &strings.Builder{}
	}
	for _, l := range fixture(t) {
		r := agentline.Decode("", l.seq, l.line)
		if err := agentlinetest.Validate(r); err != nil {
			t.Errorf("%s: %v", l.name, err)
		}
		row := rowOf(l.line)
		if row == "none" && len(r.Events) > 0 {
			t.Errorf("%s has events, want none", l.name)
		}
		fmt.Fprintf(got[row], "%s\n    %s\n", l.name, shorten(jsonText(t, r)))
		for _, note := range r.Notes {
			fmt.Fprintf(got[row], "    note: %s\n", note)
		}
	}
	for _, row := range mappingRows {
		t.Run(row, func(t *testing.T) {
			text := got[row].String()
			if text == "" {
				t.Fatal("no line of the fixture belongs to this row")
			}
			path := filepath.Join("testdata", "golden", row+".txt")
			if *update {
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			wantLines, gotLines := strings.Split(string(want), "\n"), strings.Split(text, "\n")
			for i := range max(len(wantLines), len(gotLines)) {
				var w, g string
				if i < len(wantLines) {
					w = wantLines[i]
				}
				if i < len(gotLines) {
					g = gotLines[i]
				}
				if w != g {
					t.Fatalf("line %d of %s (run with -update to accept it)\n got %s\nwant %s", i+1, path, g, w)
				}
			}
		})
	}
	files, err := filepath.Glob(filepath.Join("testdata", "golden", "*"))
	if err != nil || len(files) != len(mappingRows) {
		t.Errorf("%d golden files for %d rows (%v)", len(files), len(mappingRows), err)
	}
}

// shorten cuts a record that holds a very long text, with its size and hash.
func shorten(s string) string {
	const limit = 2000
	if len(s) <= limit {
		return s
	}
	return fmt.Sprintf("%s… (%d bytes, sha256 %x)", strings.ToValidUTF8(s[:300], ""), len(s), sha256.Sum256([]byte(s)))
}
