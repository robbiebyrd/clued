package register_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/register"
)

func syncL(name string, d time.Duration, kinds []agenthook.Kind, tk []agenthook.ToolKind, native map[string][]string) agenthook.Listener {
	return agenthook.Listener{
		Name: name, Mode: agenthook.Sync, Timeout: d, Kinds: kinds, ToolKinds: tk, NativeTools: native,
		Handle: func(_ context.Context, _ *agenthook.Event) (agenthook.Response, error) {
			return agenthook.Response{}, nil
		},
	}
}

func registry(t *testing.T, ls ...agenthook.Listener) *agenthook.Registry {
	t.Helper()
	r := &agenthook.Registry{}
	for _, l := range ls {
		if err := r.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

type doc struct {
	Hooks map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Async   bool   `json:"async"`
			Timeout int    `json:"timeout"`
		} `json:"hooks"`
	} `json:"hooks"`
}

func generate(t *testing.T, r *agenthook.Registry, statics []register.StaticEntry) ([]byte, doc) {
	t.Helper()
	b, err := register.ClaudeHooksJSON(r, claudecode.New(), statics)
	if err != nil {
		t.Fatal(err)
	}
	var d doc
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	return b, d
}

func TestClaudeHooksJSONShape(t *testing.T) {
	r := registry(t,
		syncL("a", 2*time.Second, []agenthook.Kind{agenthook.KindToolPre},
			[]agenthook.ToolKind{agenthook.ToolFileWrite, agenthook.ToolFileEdit, agenthook.ToolShell},
			map[string][]string{"claude-code": {"EnterPlanMode"}}),
		syncL("b", 1500*time.Millisecond, []agenthook.Kind{agenthook.KindToolPre},
			[]agenthook.ToolKind{agenthook.ToolFileWrite}, nil),
		syncL("c", time.Second, []agenthook.Kind{agenthook.KindSessionStart}, nil, nil),
	)
	statics := []register.StaticEntry{{Event: "SessionStart", Command: "static-sync"}, {Event: "SessionStart", Command: "static-async", Async: true}}
	b, d := generate(t, r, statics)

	if !strings.HasSuffix(string(b), "}\n") || !strings.Contains(string(b), "\n  \"hooks\": {\n    \"SessionStart\"") {
		t.Errorf("not two-space indented with a trailing newline:\n%s", b)
	}
	// Events in adapter order.
	var order []string
	dec := json.NewDecoder(strings.NewReader(string(b)))
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch v := tok.(type) {
		case json.Delim:
			if v == '{' || v == '[' {
				depth++
			} else {
				depth--
			}
		case string:
			if depth == 2 {
				order = append(order, v)
			}
		}
	}
	if got, want := strings.Join(order, ","), strings.Join(claudecode.NativeEvents(), ","); got != want {
		t.Errorf("event order\n got %s\nwant %s", got, want)
	}

	// SessionStart: statics, then the sync entry, no relay.
	ss := d.Hooks["SessionStart"]
	var cmds []string
	for _, g := range ss {
		for _, h := range g.Hooks {
			cmds = append(cmds, h.Command)
		}
	}
	if len(cmds) != 3 || cmds[0] != "static-sync" || cmds[1] != "static-async" || !strings.HasSuffix(cmds[2], "hook run --agent claude-code") {
		t.Errorf("SessionStart = %v", cmds)
	}
	// PreToolUse: sync with the union matcher and timeout ceil(3.5)+TimeoutMargin, then the async relay.
	pre := d.Hooks["PreToolUse"]
	if len(pre) != 2 || pre[0].Matcher != "Write|Edit|MultiEdit|NotebookEdit|Bash|EnterPlanMode" {
		t.Fatalf("PreToolUse = %+v", pre)
	}
	if h := pre[0].Hooks[0]; h.Async || h.Timeout != 4+register.TimeoutMargin || h.Type != "command" {
		t.Errorf("sync entry = %+v", h)
	}
	if h := pre[1].Hooks[0]; !h.Async || h.Timeout != 0 || !strings.HasSuffix(h.Command, "/hooks/event-relay\"") || pre[1].Matcher != "" {
		t.Errorf("relay entry = %+v", pre[1])
	}
	// An event with no listener has only the relay.
	if n := len(d.Hooks["Notification"]); n != 1 || !d.Hooks["Notification"][0].Hooks[0].Async {
		t.Errorf("Notification = %+v", d.Hooks["Notification"])
	}
}

func TestClaudeHooksJSONNoMatcherWhenAListenerHasNoToolFilter(t *testing.T) {
	r := registry(t,
		syncL("a", time.Second, []agenthook.Kind{agenthook.KindToolPre}, []agenthook.ToolKind{agenthook.ToolShell}, nil),
		syncL("b", time.Second, []agenthook.Kind{agenthook.KindToolPre}, nil, nil),
	)
	_, d := generate(t, r, nil)
	if m := d.Hooks["PreToolUse"][0].Matcher; m != "" {
		t.Errorf("matcher = %q, want none", m)
	}
}

func TestClaudeHooksJSONIsDeterministic(t *testing.T) {
	r := registry(t, syncL("a", time.Second, []agenthook.Kind{agenthook.KindAgentStop}, nil, nil))
	a, _ := generate(t, r, nil)
	b, _ := generate(t, r, nil)
	if string(a) != string(b) {
		t.Error("two runs differ")
	}
}

func TestClaudeHooksJSONIgnoresListenersOfOtherAgentsAndBackground(t *testing.T) {
	other := syncL("x", time.Second, []agenthook.Kind{agenthook.KindAgentStop}, nil, nil)
	other.Agents = []string{"codex"}
	bg := agenthook.Listener{Name: "bg", Mode: agenthook.Background, Timeout: time.Second, Observe: func(_ context.Context, _ *agenthook.Event) error { return nil }}
	_, d := generate(t, registry(t, other, bg), nil)
	for _, g := range d.Hooks["Stop"] {
		for _, h := range g.Hooks {
			if strings.Contains(h.Command, "hook run") {
				t.Errorf("Stop runs hook run: %+v", h)
			}
		}
	}
}
