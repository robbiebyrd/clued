package sessiontest

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// WithLineLimit is s with a limit on what one line may take, as a database
// has one for a document: the line, its original text and its record together,
// in bytes of JSON. A write with a line above it stores nothing and is
// session.ErrTooLarge, which does not say which line it was.
func WithLineLimit(s session.Store, limit int) session.Store { return lineLimit{s, limit} }

type lineLimit struct {
	session.Store
	limit int
}

func (s lineLimit) check(l session.SubagentLine) error {
	line, err := json.Marshal(l.Line)
	if err != nil {
		return err
	}
	size := len(line) + len(l.Original)
	if l.AgentLine != nil {
		raw, err := json.Marshal(l.AgentLine)
		if err != nil {
			return err
		}
		size += len(raw)
	}
	if size > s.limit {
		return fmt.Errorf("%w: a line of %d bytes", session.ErrTooLarge, size)
	}
	return nil
}

func (s lineLimit) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	for _, l := range lines {
		if err := s.check(session.SubagentLine{Line: l.Line, Original: l.Original, AgentLine: l.AgentLine}); err != nil {
			return err
		}
	}
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func (s lineLimit) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	return s.UpsertSubagentLines(ctx, []session.SubagentLine{l})
}

func (s lineLimit) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	for _, l := range lines {
		if err := s.check(l); err != nil {
			return err
		}
	}
	return s.Store.UpsertSubagentLines(ctx, lines)
}
