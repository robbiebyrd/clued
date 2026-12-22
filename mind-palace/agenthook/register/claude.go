package register

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
)

// Commands of the plugin's own hooks, relative to the plugin root Claude
// Code expands in ${CLAUDE_PLUGIN_ROOT}.
const (
	// ClaudeRunCommand is the one synchronous entry of every event a
	// synchronous listener selects.
	ClaudeRunCommand = `"${CLAUDE_PLUGIN_ROOT}/scripts/clued" hook run --agent claude-code`
	// ClaudeRelayCommand is the asynchronous capture entry of every event
	// but SessionStart (whose session-start hook captures it).
	ClaudeRelayCommand = `"${CLAUDE_PLUGIN_ROOT}/hooks/event-relay"`
)

// TimeoutMargin is added, in seconds, to the sum of a Claude event's
// listener timeouts. The listeners' own deadlines bound a hang inside the
// binary; the hook timeout only bounds the shim in front of it, which on a
// cold first use downloads the pinned release and can take far longer than a
// few seconds. A shorter timeout would kill a first-run write guard and lose
// its denial.
const TimeoutMargin = 20

// StaticEntry is a hook entry that is not a listener: a bash hook of the
// plugin that hooks.json registers as it is. A Timeout of 0 omits the field
// (Claude Code's default applies).
type StaticEntry struct {
	Event, Matcher, Command string
	Async                   bool
	Timeout                 int
}

type claudeHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Async   bool   `json:"async,omitempty"`
	Timeout int    `json:"timeout,omitempty"`
}

type claudeGroup struct {
	Matcher string       `json:"matcher,omitempty"`
	Hooks   []claudeHook `json:"hooks"`
}

// ClaudeHooksJSON renders hooks/hooks.json for ad (the Claude Code adapter):
// for each of its native events, in order, the statics of that event, then
// one synchronous `hook run` entry when a synchronous listener applies to
// the event (its matcher the union of the listeners' tool names, none when
// one of them takes any tool; its timeout the listeners' timeouts summed,
// rounded up, plus TimeoutMargin seconds), then the asynchronous event-relay entry,
// except on SessionStart. Consecutive entries with the same matcher share a
// group. The output is two-space-indented JSON with a trailing newline.
func ClaudeHooksJSON(reg *agenthook.Registry, ad agenthook.Adapter, statics []StaticEntry) ([]byte, error) {
	events := ad.NativeEvents()
	for _, s := range statics {
		if !slices.Contains(events, s.Event) {
			return nil, fmt.Errorf("register: static entry %q for unknown event %q", s.Command, s.Event)
		}
	}
	var out bytes.Buffer
	out.WriteString(`{"hooks":{`)
	for i, ev := range events {
		var groups []claudeGroup
		add := func(matcher string, h claudeHook) {
			if n := len(groups); n > 0 && groups[n-1].Matcher == matcher {
				groups[n-1].Hooks = append(groups[n-1].Hooks, h)
				return
			}
			groups = append(groups, claudeGroup{Matcher: matcher, Hooks: []claudeHook{h}})
		}
		for _, s := range statics {
			if s.Event == ev {
				add(s.Matcher, claudeHook{Type: "command", Command: s.Command, Async: s.Async, Timeout: s.Timeout})
			}
		}
		if matcher, timeout, ok := syncEntry(reg, ad, ev); ok {
			add(matcher, claudeHook{Type: "command", Command: ClaudeRunCommand, Timeout: timeout})
		}
		if ev != "SessionStart" {
			add("", claudeHook{Type: "command", Command: ClaudeRelayCommand, Async: true})
		}
		key, _ := json.Marshal(ev)
		val, err := json.Marshal(groups)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(val)
	}
	out.WriteString("}}")
	var indented bytes.Buffer
	if err := json.Indent(&indented, out.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	indented.WriteByte('\n')
	return indented.Bytes(), nil
}

// syncEntry reports the matcher and timeout of the synchronous entry of a
// native event, and whether any synchronous listener applies to it.
func syncEntry(reg *agenthook.Registry, ad agenthook.Adapter, native string) (matcher string, timeout int, ok bool) {
	kind := ad.KindOf(native)
	var names []string
	anyTool := false
	var total float64
	for _, l := range reg.All() {
		if l.Mode != agenthook.Sync {
			continue
		}
		if len(l.Agents) > 0 && !slices.Contains(l.Agents, ad.Agent()) {
			continue
		}
		if len(l.Kinds) > 0 && !slices.Contains(l.Kinds, kind) {
			continue
		}
		ok = true
		total += l.Timeout.Seconds()
		if len(l.ToolKinds) == 0 && len(l.NativeTools[ad.Agent()]) == 0 {
			anyTool = true
			continue
		}
		for _, tk := range l.ToolKinds {
			for _, n := range ad.ToolNames(tk) {
				if !slices.Contains(names, n) {
					names = append(names, n)
				}
			}
		}
		for _, n := range l.NativeTools[ad.Agent()] {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	if !ok {
		return "", 0, false
	}
	if !anyTool {
		matcher = strings.Join(names, "|")
	}
	return matcher, int(math.Ceil(total)) + TimeoutMargin, true
}
