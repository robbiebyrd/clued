// Package linestore stores the neutral record of each transcript line
// beside it: a session.Store decorator that every write of a line passes
// through on its way to the store (design 0041-he5).
package linestore

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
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
// A line that is too large for inner with its original text and its record is
// stored without the two. One that is still too large is left out and named in
// the session.LinesTooLarge that the write returns.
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
	return write(lines, func(lines []session.TranscriptLine) error {
		return s.Store.UpsertTranscriptLines(ctx, lines)
	}, func(l *session.TranscriptLine) int {
		l.Original, l.OriginalBytes, l.AgentLine = "", 0, nil
		return l.Seq
	})
}

func (s *store) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	l.Agent, l.AgentLine = s.stored(l.Agent, l.Seq, l.Line)
	return write([]session.SubagentLine{l}, func(lines []session.SubagentLine) error {
		return s.Store.UpsertSubagentLine(ctx, lines[0])
	}, bareSubagentLine)
}

func (s *store) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	lines = slices.Clone(lines)
	for i, l := range lines {
		lines[i].Agent, lines[i].AgentLine = s.stored(l.Agent, l.Seq, l.Line)
	}
	return write(lines, func(lines []session.SubagentLine) error {
		return s.Store.UpsertSubagentLines(ctx, lines)
	}, bareSubagentLine)
}

func bareSubagentLine(l *session.SubagentLine) int {
	l.Original, l.OriginalBytes, l.AgentLine = "", 0, nil
	return l.Seq
}

// write passes lines to put. The lines that are too large in any form are named
// in a session.LinesTooLarge, and all others are stored. Any other error ends
// the write. bare leaves a line without its original text and its record, and
// is its number.
func write[T session.TranscriptLine | session.SubagentLine](lines []T, put func([]T) error, bare func(*T) int) error {
	refused, err := writeParts(lines, put, bare)
	if err == nil && len(refused) > 0 {
		return session.LinesTooLarge{Seqs: refused}
	}
	return err
}

// writeParts is write that returns the numbers of the refused lines. A refusal
// as too large that names no line can be about one of them or about all of them
// together, as a proxy's limit on a request is. So the lines are written in two
// halves, each by the same rule: with a limit that takes half of them that is
// two more writes, where one by one would be hundreds. The halves are equal in
// bytes, not in lines, so that one long line is not sent again with fewer and
// fewer short ones. A line refused on its
// own is written once more as bare leaves it. Lines that a refusal names are
// not tried again: who names them has done that.
func writeParts[T session.TranscriptLine | session.SubagentLine](lines []T, put func([]T) error, bare func(*T) int) (refused []int, err error) {
	refused, err = linebatch.Refused(put(lines))
	if !errors.Is(err, session.ErrTooLarge) {
		return refused, err
	}
	if len(lines) > 1 {
		first, second := linebatch.Halve(lines)
		refused, err := writeParts(first, put, bare)
		if err != nil {
			return nil, err
		}
		more, err := writeParts(second, put, bare)
		return append(refused, more...), err
	}
	one := slices.Clone(lines)
	seq := bare(&one[0])
	refused, err = linebatch.Refused(put(one))
	if errors.Is(err, session.ErrTooLarge) {
		return []int{seq}, nil
	}
	return refused, err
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
