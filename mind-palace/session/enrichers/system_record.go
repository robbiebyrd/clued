package enrichers

import (
	"context"
	"strconv"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
)

// SystemRecordName is the name of the system-record enricher.
const SystemRecordName = "system-record"

// The subtypes a timeline and the turn statistics read. They are Claude
// Code's words; a record of another agent about the same gets them too.
const (
	subtypeTurn       = "turn_duration"
	subtypeAPIError   = "api_error"
	subtypeCompaction = "compact_boundary"
)

// SystemRecord is what the system-record enricher stores for a transcript
// line of Claude Code's type "system", and for a line of another agent about
// the end of a turn or a compaction: its subtype and the payload that subtype
// carries.
type SystemRecord struct {
	Subtype string `json:"subtype" bson:"subtype"`
	// Text is the record's content, at most 300 characters.
	Text string `json:"text,omitempty" bson:"text,omitempty"`
	// A turn_duration record, or an api_error that ended a turn.
	DurationMs int64 `json:"duration_ms,omitempty" bson:"duration_ms,omitempty"`
	// An api_error record.
	Status  int    `json:"status,omitempty" bson:"status,omitempty"`
	Message string `json:"message,omitempty" bson:"message,omitempty"`
	Retry   int    `json:"retry,omitempty" bson:"retry,omitempty"`
	// A compact_boundary record.
	Trigger    string `json:"trigger,omitempty" bson:"trigger,omitempty"`
	PreTokens  int64  `json:"pre_tokens,omitempty" bson:"pre_tokens,omitempty"`
	PostTokens int64  `json:"post_tokens,omitempty" bson:"post_tokens,omitempty"`
	// A stop_hook_summary record.
	HookCount int  `json:"hook_count,omitempty" bson:"hook_count,omitempty"`
	HookError bool `json:"hook_error,omitempty" bson:"hook_error,omitempty"`
}

// SystemRecordEnricher reads the records an agent writes between the
// messages: turn timings, API errors, compaction boundaries, hook summaries
// and away summaries.
var SystemRecordEnricher = session.Enricher{
	Name:       SystemRecordName,
	Collection: "transcript_lines",
	Enabled:    true,
	Matches: func(doc session.Doc) bool {
		_, ok := readSystemRecord(agentline.OfDoc(doc))
		return ok
	},
	Enrich: func(_ context.Context, doc session.Doc, _ session.Lookup) (any, error) {
		r, _ := readSystemRecord(agentline.OfDoc(doc))
		return r, nil
	},
}

func init() { session.Register(SystemRecordEnricher) }

// readSystemRecord reads a system record; ok is false for any other line. An
// error that ended a turn comes before the turn's duration: the line is both.
func readSystemRecord(line agentline.Record) (r SystemRecord, ok bool) {
	typ, sub, _ := strings.Cut(line.Native, ":")
	for _, e := range line.Events {
		if s := e.Step; s != nil && s.Source == record.SourceSystem && s.Extensions.Facts().Injected == nil {
			r.Text = activityDetail(s.Text())
			if s.Error != nil {
				r.Subtype = subtypeAPIError
				readError(&r, s.Error)
			}
			if c := s.Compaction; c != nil {
				r.Subtype = subtypeCompaction
				r.Trigger, r.PreTokens, r.PostTokens = c.Trigger, c.TokensBefore, c.TokensAfter
				if r.Trigger == record.TriggerLimit {
					r.Trigger = "auto"
				}
			}
		}
		if x := e.Extension; x != nil {
			if x.TurnDurationMs != nil {
				r.DurationMs = *x.TurnDurationMs
				if r.Subtype == "" {
					r.Subtype = subtypeTurn
				}
			}
			r.HookCount, r.HookError = x.HookCount, x.HookError
		}
	}
	if typ == "system" {
		r.Subtype = sub
	}
	return r, typ == "system" || r.Subtype != ""
}

// readError reads an error, whose code is an HTTP status or a word.
func readError(r *SystemRecord, e *record.ErrorInfo) {
	r.Message, r.Retry = activityDetail(e.Message), e.Extensions.Facts().Retry
	var err error
	if r.Status, err = strconv.Atoi(e.Code); err != nil && r.Message == "" {
		r.Message = e.Code
	}
}
