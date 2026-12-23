package codex_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// fixtureLine is a line as capture decodes it, with its text.
type fixtureLine struct {
	name string
	seq  int
	text string
	line any
}

// rollouts are the recorded files (testdata/README.md): the names of their
// goldens, and where the lines are.
var rollouts = map[string]string{
	"a-plain":            "a-plain/rollout-2026-12-22T16-31-04-01a29e97-953d-7812-9df1-ab437bcfe0f7.jsonl",
	"b-shell":            "b-shell/rollout-2026-12-22T16-31-20-01a29e97-d3eb-7fe2-9e26-6f17e92bd2ae.jsonl",
	"c-apply-patch":      "c-apply-patch/rollout-2026-12-22T16-31-36-01a29e98-132d-7ca3-bbbf-b1104825bf28.jsonl",
	"d-subagent-parent":  "d-subagent/rollout-2026-12-22T16-33-54-01a29e9a-2fda-7690-8e3c-979d499c38ee.jsonl",
	"d-subagent-child":   "d-subagent/rollout-2026-12-22T16-33-57-01a29e9a-399d-74a1-ac0c-986c28ea9345.jsonl",
	"e-compact":          "e-compact/rollout-2026-12-22T16-34-53-01a29e9b-15d2-7462-84c3-3ec21e74dc41.jsonl",
	"f-resume":           "f-resume/rollout-2026-12-22T16-31-04-01a29e97-953d-7812-9df1-ab437bcfe0f7.jsonl",
	"g-fork-parent-copy": "g-fork/rollout-2026-12-22T16-31-20-01a29e97-d3eb-7fe2-9e26-6f17e92bd2ae.jsonl",
	"g-fork-child":       "g-fork/rollout-2026-12-22T16-34-26-01a29e9a-ac38-7c41-9e06-cf02024ccf8a.jsonl",
	"h-interrupt":        "h-interrupt/rollout-2026-12-22T16-36-21-01a29e9c-6e69-7712-8fa0-48b574c922db.jsonl",
	"i-env-mcp":          "i-env-mcp/rollout-2026-12-22T16-37-26-01a29e9d-6ac0-72e2-85bf-2d6696518673.jsonl",
}

// recorded are the lines of one rollout.
func recorded(t testing.TB, name string) []fixtureLine {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "rollouts", filepath.FromSlash(rollouts[name])))
	if err != nil {
		t.Fatal(err)
	}
	var out []fixtureLine
	for i, text := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		out = append(out, fixtureLine{fmt.Sprintf("%s:%d", name, i), i, text, tail.DecodeLine(text)})
	}
	return out
}

// sourceFile is the end of a comment: the file of Codex that gives the shape.
var sourceFile = regexp.MustCompile(`: [\w-]+/\S+( \S+)?$`)

// synthetic are the lines of testdata/synthetic.txt, for what no recording
// shows: each has the shape Codex's source gives it, and before it a comment
// that says what it is for.
func synthetic(t testing.TB) []fixtureLine {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "synthetic.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var out []fixtureLine
	seen := map[string]bool{}
	name := ""
	for _, text := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if rest, ok := strings.CutPrefix(text, "# "); ok {
			name = sourceFile.ReplaceAllString(rest, "")
			continue
		}
		if name == "" || seen[name] {
			t.Fatalf("a line has no name of its own: %.80s", text)
		}
		seen[name] = true
		out = append(out, fixtureLine{name, len(out), text, tail.DecodeLine(text)})
		name = ""
	}
	return out
}

// fixture is every line there is.
func fixture(t testing.TB) []fixtureLine {
	t.Helper()
	out := synthetic(t)
	for name := range rollouts {
		out = append(out, recorded(t, name)...)
	}
	return out
}

// named decodes the synthetic line of that name.
func named(t testing.TB, name string) record.Record {
	t.Helper()
	for _, l := range synthetic(t) {
		if l.name == name {
			return codex.Decode(l.seq, l.line)
		}
	}
	t.Fatalf("no synthetic line %q", name)
	return record.Record{}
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
