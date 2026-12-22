package sessionevents

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/collect/snapshot"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// maxNameRunes caps the client-supplied strings copied into a preview.
const maxNameRunes = 256

// capRunes truncates s to n runes.
func capRunes(s string, n int) string {
	if rs := []rune(s); len(rs) > n {
		return string(rs[:n])
	}
	return s
}

// capString is v capped to maxNameRunes when it is a string, nil otherwise.
func capString(v any) any {
	if str, ok := v.(string); ok {
		return capRunes(str, maxNameRunes)
	}
	return nil
}

// excerptRunes is the length of the excerpt of a preview.
const excerptRunes = 512

// syntheticHookNames are hook events the daemon writes itself; they are
// published as other topics (or by other sections), never as hook.*.
var syntheticHookNames = map[string]bool{
	session.StateChangedEventName: true,
	session.ModelChangedEventName: true,
	session.LimitsEventName:       true,
	session.MemoryEventName:       true,
	snapshot.EventName:            true,
}

// hookEvent is what a real hook event publishes, read before the inner
// write so a store that keeps or changes the record cannot affect it.
type hookEvent struct {
	account, session string
	typ              string
	at               time.Time
	data             json.RawMessage
	preview          map[string]any
}

// snake turns a hook event name ("UserPromptSubmit") into snake case
// ("user_prompt_submit").
func snake(name string) string {
	rs := []rune(name)
	var b strings.Builder
	for i, r := range rs {
		if unicode.IsUpper(r) && i > 0 {
			prev := rs[i-1]
			nextLower := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// hookType is the event type of a hook event name: its own type when the
// catalogue lists it, hook.other otherwise.
func hookType(name string) string {
	typ := events.TypePrefix + events.TopicHook + "." + snake(name)
	if _, ok := events.Lookup(typ); ok {
		return typ
	}
	return events.TypePrefix + events.TopicHook + ".other"
}

// newHookEvent reads a hook record; nil when it is not published (a
// synthetic name, no name, no account or no session).
func (s *store) newHookEvent(ev session.Doc) *hookEvent {
	name, _ := ev["hook_event_name"].(string)
	account, _ := ev["account_id"].(string)
	sessionID, _ := ev["session_id"].(string)
	if name == "" || account == "" || sessionID == "" || syntheticHookNames[name] {
		return nil
	}
	body := make(map[string]any, len(ev))
	for k, v := range ev {
		if k != "account_id" {
			body[k] = v
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		s.opts.Logger.Warn("sessionevents: encoding a hook event", "hook", name, "error", err)
		return nil
	}
	h := &hookEvent{
		account: account, session: sessionID, typ: hookType(name),
		at: s.eventTime(ev["created_at"]), data: raw,
	}
	if len(raw) > events.MaxFullBytes {
		h.preview = map[string]any{
			"hook_event_name": capRunes(name, maxNameRunes),
			"tool_name":       capString(ev["tool_name"]),
			"tool_use_id":     capString(ev["tool_use_id"]),
			"created_at":      h.at.UTC().Format(time.RFC3339Nano),
			"excerpt":         hookExcerpt(ev),
		}
		if ae := agentEventPreview(ev); ae != nil {
			h.preview["agent_event"] = ae
		}
	}
	return h
}

// agentEventPreview is the neutral kind and tool name of a hook event: the
// agent_event the document carries (agentstore.Wrap, outermost, has set
// it), else what the adapter of its agent decodes; nil for a record with
// neither.
func agentEventPreview(ev session.Doc) map[string]any {
	if ae := ev.Map("agent_event"); ae != nil {
		if kind, ok := ae.String("kind"); ok && kind != "" {
			out := map[string]any{"kind": capRunes(kind, maxNameRunes)}
			if name, _ := ae.Map("tool").String("name"); name != "" {
				out["tool"] = map[string]any{"name": capRunes(name, maxNameRunes)}
			}
			return out
		}
	}
	decoded, err := agentstore.Decode(ev)
	if err != nil {
		return nil
	}
	out := map[string]any{"kind": string(decoded.Kind)}
	if decoded.Tool != nil && decoded.Tool.Name != "" {
		out["tool"] = map[string]any{"name": capRunes(decoded.Tool.Name, maxNameRunes)}
	}
	return out
}

// hookExcerpt is the first 512 characters of the JSON of tool_input, or of
// prompt when there is none.
func hookExcerpt(ev session.Doc) string {
	v, ok := ev["tool_input"]
	if !ok {
		if v, ok = ev["prompt"]; !ok {
			return ""
		}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	if rs := []rune(string(raw)); len(rs) > excerptRunes {
		return string(rs[:excerptRunes])
	}
	return string(raw)
}

// publishHook publishes a hook event after the inner write succeeded.
func (s *store) publishHook(h *hookEvent) {
	if h == nil {
		return
	}
	s.publishWith(h.account, h.session, held{
		typ: h.typ, at: h.at, data: h.data, preview: h.preview,
		fetch: &events.Fetch{MCP: &events.FetchMCP{
			Tool: "get_activities", Args: map[string]any{"session_id": h.session},
		}},
	})
}
