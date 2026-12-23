// Package linestore stores the neutral record of each transcript line
// beside it: a session.Store decorator that every write of a line passes
// through on its way to the store (design 0041-he5).
package linestore

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// store is a session.Store that gives each line it writes its record.
type store struct {
	session.Store
	// decode is agentline.Decode; a test sets another.
	decode func(agent string, seq int, line any) record.Record
}

// Wrap returns inner with the three writes of lines filling AgentLine from
// the line itself, whatever the caller put there; everything else passes
// through. A line is always passed on: one that cannot be read has a record
// with less in it, and Noted counts it. A line sent with Claude Code's name
// is stored without one, as every line of Claude Code.
//
// Wrap must sit INSIDE the redacting store, so that the record is made from
// the masked line: it keeps the line's folder, model and tool names, any of
// which can hold a secret.
func Wrap(inner session.Store) session.Store {
	return &store{Store: inner, decode: agentline.Decode}
}

func (s *store) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	lines = slices.Clone(lines)
	for i, l := range lines {
		lines[i].Agent, lines[i].AgentLine = s.stored(l.Agent, l.Seq, l.Line)
	}
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func (s *store) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	l.Agent, l.AgentLine = s.stored(l.Agent, l.Seq, l.Line)
	return s.Store.UpsertSubagentLine(ctx, l)
}

func (s *store) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	lines = slices.Clone(lines)
	for i, l := range lines {
		lines[i].Agent, lines[i].AgentLine = s.stored(l.Agent, l.Seq, l.Line)
	}
	return s.Store.UpsertSubagentLines(ctx, lines)
}

// stored is the agent a line is stored with, "" for Claude Code, and the
// part of its record that is kept.
func (s *store) stored(agent string, seq int, line any) (string, *record.Record) {
	if agent == "" || agent == session.AgentClaudeCode {
		return "", s.record(session.AgentClaudeCode, seq, line)
	}
	return agent, s.record(agent, seq, line)
}

// record is the part of the line's record that is kept. A panic, or a
// record above maxRecord, gives the header alone.
func (s *store) record(agent string, seq int, line any) (out *record.Record) {
	defer func() {
		if recover() != nil {
			out = &record.Record{Agent: agent}
			noted.add(agent, lineType(line), []string{"the line could not be decoded"})
		}
	}()
	r := s.decode(agent, seq, line)
	kept, notes := r.Stored(), r.Notes
	if raw, _ := json.Marshal(kept); len(raw) > maxRecord {
		kept.Events = nil
		notes = append(slices.Clone(notes), "its record is too large to keep")
	}
	if len(notes) > 0 {
		native := r.Native
		if native == "" {
			native = lineType(line)
		}
		noted.add(agent, native, notes)
	}
	return &kept
}

// maxRecord is the largest record that is kept with its events, in bytes of
// JSON. MongoDB refuses a document above 16 MiB, line and record together.
const maxRecord = 1 << 20

// lineType is the type the line itself names, for a record that has none:
// the adapter panicked, or there is no adapter.
func lineType(line any) string {
	l := value.Object(line)
	typ := value.Str(l, "type")
	if sub := value.Str(value.Object(l["payload"]), "type"); sub != "" {
		typ += ":" + sub
	}
	return typ
}

// maxTypes is how many types of lines are named in one process. A type
// comes from the line, so a broken client could send a new one each time.
const maxTypes = 100

// otherTypes counts the lines of the types past maxTypes.
const otherTypes = "other types"

// notes counts the lines whose record has notes, by type.
type notes struct {
	mu     sync.Mutex
	counts map[string]int
}

var noted = &notes{}

// add counts a line and logs its type the first time. What it logs is the
// agent, the type (quoted, at most 64 characters) and the adapter's notes,
// which never quote the line.
func (n *notes) add(agent, native string, why []string) {
	typ := fmt.Sprintf("%.64q %.64q", agent, native)
	n.mu.Lock()
	if _, known := n.counts[typ]; !known && len(n.counts) >= maxTypes {
		typ = otherTypes
	}
	if n.counts == nil {
		n.counts = map[string]int{}
	}
	n.counts[typ]++
	first := n.counts[typ] == 1
	n.mu.Unlock()
	switch {
	case !first:
	case typ == otherTypes:
		log.Printf("clued: transcript lines of more than %d types were not fully read; the rest are only counted", maxTypes)
	default:
		log.Printf("clued: a transcript line of type %s is stored, but was not fully read: %s (logged once for each type)", typ, strings.Join(why, "; "))
	}
}

// Noted is how many lines this process wrote whose record has notes, by
// agent and type, both quoted: `"codex" "event_msg:item_started"`. An
// unknown type here means that an agent's new release writes something its
// adapter does not know.
func Noted() map[string]int {
	noted.mu.Lock()
	defer noted.mu.Unlock()
	return maps.Clone(noted.counts)
}
