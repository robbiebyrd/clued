// Package agentstore fills `agent_event` on hook events as they are
// inserted: the neutral projection of what the agent reported.
package agentstore

import (
	"context"
	"encoding/json"
	"maps"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// defaultAgent names the adapter that decodes a document with no clued_agent.
const defaultAgent = "claude-code"

// store is a session.Store that projects hook events on insert.
type store struct {
	session.Store
	adapters map[string]agenthook.Adapter
}

// Wrap returns inner with InsertHookEvent filling agent_event: the clued
// records (session.CluedRecordNames) become agent "clued" kind "other";
// anything else is decoded by the adapter named by its clued_agent
// ("claude-code" when absent) and projected; a decode failure or an unknown
// agent gives kind "other" with the native name. A document that already
// has agent_event is passed on unchanged.
//
// ORDER IS LOAD-BEARING: Wrap must sit OUTSIDE the redacting store
// (agentstore.Wrap(redact.FromConfig(inner))). The projection needs tool_input,
// which metadata-only capture strips, and the redactor then drops
// agent_event.tool.command (metadata-only) or masks secrets in it, together
// with the rest of the document. Inside the redactor the Codex apply_patch
// files would be lost, and the shell command would be stored unredacted.
// cli's TestCapturing* tests pin the production chain.
func Wrap(inner session.Store, adapters map[string]agenthook.Adapter) session.Store {
	return &store{Store: inner, adapters: adapters}
}

// Unwrap is for session.ExcluderOf.
func (s *store) Unwrap() session.Store { return s.Store }

func (s *store) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	if _, has := ev["agent_event"]; !has {
		out := maps.Clone(ev)
		out["agent_event"] = ProjectDoc(ev, s.adapters)
		ev = out
	}
	return s.Store.InsertHookEvent(ctx, ev)
}

// ProjectDoc is the one rule that gives a stored hook event its agent_event,
// shared by the insert decorator and the Filler: the clued records
// (session.CluedRecordNames) become agent "clued" kind "other"; anything
// else is decoded by the adapter named by its clued_agent ("claude-code"
// when absent) and projected; a decode failure or an unknown agent gives
// kind "other" with the native name.
func ProjectDoc(doc session.Doc, adapters map[string]agenthook.Adapter) map[string]any {
	name, _ := doc.String("hook_event_name")
	if isClued(name) {
		return map[string]any{"v": 1, "agent": agenthook.AgentClued, "kind": string(agenthook.KindOther), "native": name}
	}
	return project(doc, name, adapters)
}

func isClued(name string) bool {
	for _, n := range session.CluedRecordNames {
		if n == name {
			return true
		}
	}
	return false
}

func project(ev session.Doc, name string, adapters map[string]agenthook.Adapter) map[string]any {
	agent, _ := ev.String("clued_agent")
	if agent == "" {
		agent = defaultAgent
	}
	fallback := map[string]any{"v": 1, "agent": agent, "kind": string(agenthook.KindOther)}
	if name != "" {
		fallback["native"] = name
	}
	a, ok := adapters[agent]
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
