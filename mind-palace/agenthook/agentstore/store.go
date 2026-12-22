// Package agentstore fills `agent_event` on hook events as they are
// inserted: the neutral projection of what the agent reported.
package agentstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// DefaultAgent decodes a document with no clued_agent.
const DefaultAgent = "claude-code"

// Store is a session.Store that projects hook events on insert.
type Store struct {
	session.Store
	adapters map[string]agenthook.Adapter
}

// Wrap returns inner with InsertHookEvent filling agent_event: the clued
// records (session.CluedRecordNames) become agent "clued" kind "other";
// anything else is decoded by the adapter named by its clued_agent
// ("claude-code" when absent) and projected; a decode failure or an unknown
// agent gives kind "other" with the native name. A document that already
// has agent_event is passed on unchanged. Wrap it outside the redacting
// store, so the projection sees the original tool input.
func Wrap(inner session.Store, adapters map[string]agenthook.Adapter) session.Store {
	return &Store{Store: inner, adapters: adapters}
}

func (s *Store) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	if _, has := ev["agent_event"]; !has {
		name, _ := ev.String("hook_event_name")
		var proj map[string]any
		if isClued(name) {
			proj = map[string]any{"v": 1, "agent": agenthook.AgentClued, "kind": string(agenthook.KindOther), "native": name}
		} else {
			proj = s.project(ev, name)
		}
		out := make(session.Doc, len(ev)+1)
		for k, v := range ev {
			out[k] = v
		}
		out["agent_event"] = proj
		ev = out
	}
	return s.Store.InsertHookEvent(ctx, ev)
}

func isClued(name string) bool {
	for _, n := range session.CluedRecordNames {
		if n == name {
			return true
		}
	}
	return false
}

func (s *Store) project(ev session.Doc, name string) map[string]any {
	agent, _ := ev.String("clued_agent")
	if agent == "" {
		agent = DefaultAgent
	}
	fallback := map[string]any{"v": 1, "agent": agent, "kind": string(agenthook.KindOther)}
	if name != "" {
		fallback["native"] = name
	}
	a, ok := s.adapters[agent]
	if !ok {
		return fallback
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return fallback
	}
	decoded, err := a.Decode(payload, time.Now())
	if err != nil || decoded == nil {
		return fallback
	}
	if decoded.Agent == "" {
		decoded.Agent = agent
	}
	return agenthook.Projection(decoded)
}
