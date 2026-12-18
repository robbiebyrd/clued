package events

import (
	"sort"
	"strings"
)

const (
	// TypePrefix starts every event type of the open event protocol.
	TypePrefix = "cloud.clued."
	// SchemaBase is where the JSON Schema of each type lives; the schema of
	// a type is SchemaBase + Short(type) + ".json".
	SchemaBase = "https://clued.cloud/schemas/events/v1/"
	// MaxFullBytes is the largest encoded data an event carries in full.
	MaxFullBytes = 16 << 10
)

// Topics; the topic of a type is the segment after TypePrefix.
const (
	TopicPlan       = "plan"
	TopicStory      = "story"
	TopicTemplate   = "template"
	TopicSession    = "session"
	TopicHook       = "hook"
	TopicTranscript = "transcript"
	TopicContext    = "context"
	TopicMemory     = "memory"
	TopicLimits     = "limits"
	TopicUsage      = "usage"
	TopicCode       = "code"
	TopicGraph      = "graph"
	TopicGitHub     = "github"
	TopicStream     = "stream"
)

// TypeInfo is one row of the catalogue.
type TypeInfo struct {
	Type  string
	Topic string
	// HighVolume topics are delivered only when a subscription names them.
	HighVolume bool
}

var catalog = map[string]TypeInfo{}

// register adds rows to the catalogue; topic files call it from init and a
// duplicate type is a programming error.
func register(infos ...TypeInfo) {
	for _, ti := range infos {
		if _, dup := catalog[ti.Type]; dup {
			panic("events: duplicate catalogue type " + ti.Type)
		}
		catalog[ti.Type] = ti
	}
}

// Lookup returns the catalogue row of a type.
func Lookup(typ string) (TypeInfo, bool) {
	ti, ok := catalog[typ]
	return ti, ok
}

// Types returns every row, sorted by Type.
func Types() []TypeInfo {
	out := make([]TypeInfo, 0, len(catalog))
	for _, ti := range catalog {
		out = append(out, ti)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

// Topics returns every topic name, sorted.
func Topics() []string {
	out := []string{
		TopicPlan, TopicStory, TopicTemplate, TopicSession, TopicHook,
		TopicTranscript, TopicContext, TopicMemory, TopicLimits, TopicUsage,
		TopicCode, TopicGraph, TopicGitHub, TopicStream,
	}
	sort.Strings(out)
	return out
}

// Short is the type without TypePrefix ("hook.pre_tool_use").
func Short(typ string) string {
	return strings.TrimPrefix(typ, TypePrefix)
}

func rows(topic string, names ...string) []TypeInfo {
	out := make([]TypeInfo, len(names))
	for i, n := range names {
		out[i] = TypeInfo{Type: TypePrefix + topic + "." + n, Topic: topic}
	}
	return out
}
