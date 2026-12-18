package sessionevents

import (
	"container/list"
	"context"
	"crypto/sha256"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

const (
	// maxSectionBody caps the body of one section in a context.changed event.
	maxSectionBody = 4 << 10
	// maxContextEntries bounds the snapshots kept for comparison.
	maxContextEntries  = 1024
	typeContextChanged = "cloud.clued.context.changed"
)

type contextKey struct{ account, key string }

type contextEntry struct {
	key    contextKey
	hashes map[string][sha256.Size]byte
}

// contextLRU is a bounded LRU of the last snapshot of each (account, session
// or cwd): section name -> SHA-256 of the body. The account is part of the key
// so two accounts never share comparison state. It has its own mutex, so no
// hashing happens under the store's.
type contextLRU struct {
	mu    sync.Mutex
	max   int
	order *list.List // front = most recently used
	byKey map[contextKey]*list.Element
}

func newContextLRU(max int) *contextLRU {
	return &contextLRU{max: max, order: list.New(), byKey: map[contextKey]*list.Element{}}
}

// get returns a copy of the entry's hashes and whether it existed.
func (c *contextLRU) get(k contextKey) (map[string][sha256.Size]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.byKey[k]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	old := el.Value.(*contextEntry).hashes
	out := make(map[string][sha256.Size]byte, len(old))
	for n, h := range old {
		out[n] = h
	}
	return out, true
}

func (c *contextLRU) put(k contextKey, hashes map[string][sha256.Size]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.byKey[k]; ok {
		el.Value.(*contextEntry).hashes = hashes
		c.order.MoveToFront(el)
		return
	}
	c.byKey[k] = c.order.PushFront(&contextEntry{key: k, hashes: hashes})
	for c.order.Len() > c.max {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.byKey, last.Value.(*contextEntry).key)
	}
}

// contextChange is what one ContextCollected event adds to the last one.
type contextChange struct {
	account, sessionID, cwd string
	key                     contextKey
	initial                 bool
	changed, removed        []string
	sections                map[string]any
	hashes                  map[string][sha256.Size]byte
}

// diffContext reads ev (before the inner write) and compares it with the
// last snapshot of its session or cwd. It changes no state; commitContext
// does, after the inner write succeeded. ok is false when there is nothing
// to publish.
func (s *store) diffContext(ev map[string]any) (c contextChange, ok bool) {
	c.account, _ = ev["account_id"].(string)
	if c.account == "" {
		return c, false
	}
	c.sessionID, _ = ev["session_id"].(string)
	c.cwd, _ = ev["cwd"].(string)
	if c.sessionID != "" {
		c.key = contextKey{c.account, c.sessionID}
	} else if c.cwd != "" {
		c.key = contextKey{c.account, "cwd:" + c.cwd}
	} else {
		return c, false
	}
	bodies := map[string]string{}
	switch m := ev["sections"].(type) {
	case map[string]any:
		for n, v := range m {
			bodies[n], _ = v.(string)
		}
	case map[string]string:
		for n, v := range m {
			bodies[n] = v
		}
	}
	old, existed := s.ctxSeen.get(c.key)
	c.initial = !existed
	c.hashes = make(map[string][sha256.Size]byte, len(bodies))
	c.sections = map[string]any{}
	c.changed = []string{}
	c.removed = []string{}
	for n, b := range bodies {
		h := sha256.Sum256([]byte(b))
		c.hashes[n] = h
		if prev, had := old[n]; had && prev == h {
			continue
		}
		c.changed = append(c.changed, n)
		body, truncated := capBody(b)
		c.sections[n] = map[string]any{"body": body, "truncated": truncated}
	}
	for n := range old {
		if _, still := bodies[n]; !still {
			c.removed = append(c.removed, n)
		}
	}
	sort.Strings(c.changed)
	sort.Strings(c.removed)
	if existed && len(c.changed) == 0 && len(c.removed) == 0 {
		return c, false
	}
	return c, true
}

// capBody cuts body at maxSectionBody bytes without splitting a rune.
func capBody(body string) (string, bool) {
	if len(body) <= maxSectionBody {
		return body, false
	}
	cut := maxSectionBody
	for cut > 0 && !utf8.RuneStart(body[cut]) {
		cut--
	}
	return body[:cut], true
}

// commitContext records the snapshot as compared and publishes the change;
// call it only after the inner write succeeded. Over events.MaxFullBytes the
// event becomes a preview: what changed, without the bodies, and where to
// read them.
func (s *store) commitContext(c contextChange, at time.Time) {
	s.ctxSeen.put(c.key, c.hashes)
	data := map[string]any{
		"cwd": c.cwd, "initial": c.initial,
		"changed": c.changed, "removed": c.removed, "sections": c.sections,
	}
	preview := map[string]any{
		"cwd": c.cwd, "initial": c.initial, "changed": c.changed, "removed": c.removed,
	}
	if c.sessionID != "" {
		data["session_id"] = c.sessionID
		preview["session_id"] = c.sessionID
		s.publishWith(c.account, c.sessionID, held{
			typ: typeContextChanged, at: at, data: data, preview: preview,
			fetch: &events.Fetch{MCP: &events.FetchMCP{
				Tool: "get_session_context", Args: map[string]any{"session_id": c.sessionID}}},
		})
		return
	}
	// No session: the event goes out at account scope with the cwd as its
	// subject; no project is known.
	built, err := events.Build(events.Spec{
		Type:    typeContextChanged,
		Route:   events.Route{Account: c.account},
		Subject: c.cwd,
		At:      at,
		Data:    data,
		Preview: preview,
		Fetch: &events.Fetch{MCP: &events.FetchMCP{
			Tool: "prime_context", Args: map[string]any{"cwd": c.cwd}}},
	})
	if err != nil {
		s.opts.Logger.Warn("sessionevents: building an event", "type", typeContextChanged, "error", err)
		return
	}
	s.pub.Publish(built)
}

// insertContext stores a ContextCollected event and publishes what changed
// in it since the last one of its session (or cwd). Everything published is
// read from ev before the inner call; the comparison state moves only when
// the inner write succeeded.
func (s *store) insertContext(ctx context.Context, ev session.Doc) error {
	c, ok := s.diffContext(ev)
	at := s.eventTime(ev["collected_at"])
	if err := s.Store.InsertHookEvent(ctx, ev); err != nil {
		return err
	}
	if ok {
		s.commitContext(c, at)
	}
	return nil
}
