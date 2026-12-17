package sessionevents

import (
	"context"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	typeMemorySaved     = "cloud.clued.memory.saved"
	typeMemoryForgotten = "cloud.clued.memory.forgotten"
	typeLimitsSampled   = "cloud.clued.limits.sampled"
	typeUsageRecorded   = "cloud.clued.usage.recorded"
	// excerptBytes is the text a memory.saved preview keeps.
	excerptBytes = 1024
)

// insertDerived is InsertHookEvent for the synthetic MemorySaved and
// LimitsSampled events. What is published is read before the inner call, so
// a store that keeps or changes ev cannot affect the event; a duplicate the
// store drops publishes again (delivery is at least once).
func (s *store) insertDerived(ctx context.Context, name string, ev session.Doc) error {
	account, _ := ev["account_id"].(string)
	var pub func()
	switch name {
	case session.MemoryEventName:
		pub = s.memorySaved(account, ev)
	default:
		pub = s.limitsSampled(account, ev)
	}
	if err := s.Store.InsertHookEvent(ctx, ev); err != nil {
		return err
	}
	if pub != nil {
		pub()
	}
	return nil
}

func (s *store) memorySaved(account string, ev session.Doc) func() {
	mem := ev.Map("memory")
	str := func(k string) string { v, _ := mem[k].(string); return v }
	if str("kind") == "" || str("hash") == "" {
		// No memory record to report; an event without kind and hash would
		// break the schema.
		return nil
	}
	sid, _ := ev["session_id"].(string)
	if sid == "" {
		sid = str("session_id")
	}
	at := s.eventTime(ev["created_at"])
	data := map[string]any{"kind": str("kind"), "hash": str("hash"), "text": str("text")}
	preview := map[string]any{"kind": str("kind"), "hash": str("hash"), "excerpt": excerpt(str("text"), excerptBytes)}
	for _, k := range []string{"id", "day", "month"} {
		if v := str(k); v != "" {
			data[k], preview[k] = v, v
		}
	}
	if sid != "" {
		data["session_id"], preview["session_id"] = sid, sid
	}
	h := held{typ: typeMemorySaved, at: at, data: data, preview: preview,
		fetch: &events.Fetch{MCP: &events.FetchMCP{Tool: "search_memory"}}}
	return func() { s.publishHeld(account, sid, h) }
}

func (s *store) limitsSampled(account string, ev session.Doc) func() {
	sid, _ := ev["session_id"].(string)
	data := make(map[string]any, len(ev))
	for k, v := range ev {
		if k != "account_id" {
			data[k] = deepCopy(v)
		}
	}
	at := s.eventTime(ev["sampled_at"])
	if _, ok := ev["sampled_at"]; !ok {
		at = s.eventTime(ev["created_at"])
	}
	return func() { s.publish(account, sid, typeLimitsSampled, at, data) }
}

// DeleteMemory publishes memory.forgotten at account scope when records went.
func (s *store) DeleteMemory(ctx context.Context, d session.MemoryDelete) (int, error) {
	n, err := s.Store.DeleteMemory(ctx, d)
	// A delete publishes even under the replay mark (replayed reports
	// nothing new; a delete always does).
	if err != nil || n <= 0 || d.AccountID == "" {
		return n, err
	}
	s.emit(d.AccountID, "", "", held{typ: typeMemoryForgotten, at: s.opts.Now(), data: map[string]any{"count": n}})
	return n, nil
}

// InsertOtelEvents publishes one usage.recorded notice per (account, session)
// of the batch when the store kept any of it. The store does not say which
// events were new, so the notice carries the batch's counts, not sums.
func (s *store) InsertOtelEvents(ctx context.Context, batch []session.OtelEvent) (int, error) {
	type key struct{ account, session string }
	received := map[key]int{}
	var order []key
	for _, e := range batch {
		if e.AccountID == "" || e.SessionID == "" {
			continue
		}
		k := key{e.AccountID, e.SessionID}
		if received[k] == 0 {
			order = append(order, k)
		}
		received[k]++
	}
	stored, err := s.Store.InsertOtelEvents(ctx, batch)
	if err != nil || stored <= 0 || replayed(ctx) {
		return stored, err
	}
	now := s.opts.Now()
	for _, k := range order {
		s.publishHeld(k.account, k.session, held{
			typ: typeUsageRecorded, at: now,
			data: map[string]any{"session_id": k.session, "received": received[k], "stored_in_batch": stored},
			fetch: &events.Fetch{MCP: &events.FetchMCP{
				Tool: "get_session_context", Args: map[string]any{"session_id": k.session}}},
		})
	}
	return stored, nil
}

// publishHeld is publish for an event with a preview and a fetch hint; with
// no session the event goes out at account scope at once.
func (s *store) publishHeld(account, sessionID string, h held) {
	if account == "" {
		return
	}
	if sessionID == "" {
		s.emit(account, "", "", h)
		return
	}
	s.publishWith(account, sessionID, h)
}

// excerpt cuts text to at most n bytes without splitting a rune.
func excerpt(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

// deepCopy copies nested maps and slices, so a held event shares nothing
// with the record the store keeps.
func deepCopy(v any) any {
	switch t := v.(type) {
	case session.Doc:
		return deepCopy(map[string]any(t))
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = deepCopy(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = deepCopy(e)
		}
		return out
	}
	return v
}
