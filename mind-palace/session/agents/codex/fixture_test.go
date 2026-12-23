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
	"a-plain":             "a-plain/rollout-2026-12-22T16-31-04-01a29e97-953d-7812-9df1-ab437bcfe0f7.jsonl",
	"b-shell":             "b-shell/rollout-2026-12-22T16-31-20-01a29e97-d3eb-7fe2-9e26-6f17e92bd2ae.jsonl",
	"c-apply-patch":       "c-apply-patch/rollout-2026-12-22T16-31-36-01a29e98-132d-7ca3-bbbf-b1104825bf28.jsonl",
	"d-subagent-parent":   "d-subagent/rollout-2026-12-22T16-33-54-01a29e9a-2fda-7690-8e3c-979d499c38ee.jsonl",
	"d-subagent-child":    "d-subagent/rollout-2026-12-22T16-33-57-01a29e9a-399d-74a1-ac0c-986c28ea9345.jsonl",
	"e-compact":           "e-compact/rollout-2026-12-22T16-34-53-01a29e9b-15d2-7462-84c3-3ec21e74dc41.jsonl",
	"f-resume":            "f-resume/rollout-2026-12-22T16-31-04-01a29e97-953d-7812-9df1-ab437bcfe0f7.jsonl",
	"g-fork-parent-copy":  "g-fork/rollout-2026-12-22T16-31-20-01a29e97-d3eb-7fe2-9e26-6f17e92bd2ae.jsonl",
	"g-fork-child":        "g-fork/rollout-2026-12-22T16-34-26-01a29e9a-ac38-7c41-9e06-cf02024ccf8a.jsonl",
	"h-interrupt":         "h-interrupt/rollout-2026-12-22T16-36-21-01a29e9c-6e69-7712-8fa0-48b574c922db.jsonl",
	"i-env-mcp":           "i-env-mcp/rollout-2026-12-22T16-37-26-01a29e9d-6ac0-72e2-85bf-2d6696518673.jsonl",
	"j-reasoning":         "j-reasoning/rollout-2026-12-23T14-18-00-01a2a344-203e-7711-bc35-38c9093d68cd.jsonl",
	"k-image":             "k-image/rollout-2026-12-23T14-18-43-01a2a344-c68c-7ce0-be7f-96b47cbc767d.jsonl",
	"l-api-error-model":   "l-api-error/rollout-2026-12-23T14-18-47-01a2a344-d6aa-7ae2-9446-75e67adbc40a.jsonl",
	"l-api-error-network": "l-api-error/rollout-2026-12-23T14-21-45-01a2a347-8eae-7e31-8b05-1fe1351e5808.jsonl",
	"m-running":           "m-running/rollout-2026-12-23T14-20-53-01a2a346-c4e2-7f42-9518-ec683f1d6533.jsonl",
	"n-mcp":               "n-mcp/rollout-2026-12-23T14-21-26-01a2a347-44f2-7bb2-9f97-e9e0a0fa7932.jsonl",
	"o-refused":           "o-refused/rollout-2026-12-23T14-23-36-01a2a349-412b-72c0-836a-3922f9d2a46c.jsonl",
	"p-policy-script":     "p-policy/rollout-2026-12-23T14-21-53-01a2a347-acdd-7561-80fe-aa3aa643b019.jsonl",
	"p-policy-direct":     "p-policy/rollout-2026-12-23T14-23-06-01a2a348-ca75-7313-ba62-f797f7565c89.jsonl",
	"q-direct":            "q-direct/rollout-2026-12-23T14-22-19-01a2a348-130d-74a3-aa03-5c687df1f04f.jsonl",
	"r-web-search-hosted": "r-web-search/rollout-2026-12-23T14-22-54-01a2a348-9d7c-77d1-8745-fa08e8736052.jsonl",
	"r-web-search-script": "r-web-search/rollout-2026-12-23T14-23-18-01a2a348-f985-7eb1-a240-14a7f65388de.jsonl",
	"s-revert-first":      "s-revert/rollout-2026-12-23T14-24-53-01a2a34a-6bdd-7f51-95fc-a58e67e735c2.jsonl",
	"s-revert-second":     "s-revert/rollout-2026-12-23T14-25-18-01a2a34a-6bdd-7f51-95fc-a58e67e735c2_01a2a34a-d004-7671-92bd-3f0a6a886275.jsonl",
	"t-legacy-script":     "t-legacy/rollout-2026-12-23T14-26-11-01a2a34b-9b90-7840-bae2-56d44ccc6fd2.jsonl",
	"t-legacy-direct":     "t-legacy/rollout-2026-12-23T14-26-44-01a2a34c-1cc9-7043-951a-dfff9240f9fd.jsonl",
	"u-declined-direct":   "u-declined/rollout-2026-12-23T14-28-52-01a2a34e-10bc-7372-aa57-a47e909cb2b9.jsonl",
	"u-declined-script":   "u-declined/rollout-2026-12-23T14-29-05-01a2a34e-4723-7fb0-9e7f-9ef922bad7b9.jsonl",
	"v-script-tools":      "v-script-tools/rollout-2026-12-23T14-29-26-01a2a34e-9700-78c2-a3e6-c3a5bab60703.jsonl",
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
var sourceFile = regexp.MustCompile(`: [\w-]+/\S+( .*)?$`)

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
