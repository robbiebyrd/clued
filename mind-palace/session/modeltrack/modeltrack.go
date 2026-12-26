// Package modeltrack keeps a session's model up to date from what the
// capture sees: the model a transcript line names (an answer of Claude Code,
// a turn_context or a usage record of Codex) and the one a status-line
// sample (LimitsSampled) carries. A change sets the session's model and
// records a ModelChanged hook event, so a session's model switches are a
// queryable sequence. The daemon, the catch-up of the relay, the backfill
// and the hook ingest all go through it.
package modeltrack

import (
	"context"
	"errors"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
)

// The sources a ModelChanged event names.
const (
	SourceTranscript = "transcript"
	SourceLimits     = "limits"
)

// Observe records that model served the session at the time at, as learned
// from the transcript line seq (negative when the source is not a line).
// It sets the session's model when it differs and then records a
// ModelChanged event; a session the store does not have is ErrNotFound and
// nothing is recorded. It reports whether the model changed.
func Observe(ctx context.Context, store session.Store, accountID, sessionID, model string, seq int, at time.Time, source string) (bool, error) {
	return observe(ctx, store, store.SetModel, accountID, sessionID, model, seq, at, source)
}

// ObserveLate is Observe for a hook event that is stored later than it came:
// what a newer event said of the session stays (session.Store.SetModelIfNewest).
func ObserveLate(ctx context.Context, store session.Store, accountID, sessionID, model string, at time.Time, source string) (bool, error) {
	return observe(ctx, store, store.SetModelIfNewest, accountID, sessionID, model, -1, at, source)
}

func observe(ctx context.Context, store session.Store, set func(ctx context.Context, accountID, sessionID, model string, at time.Time) (string, bool, error), accountID, sessionID, model string, seq int, at time.Time, source string) (bool, error) {
	if model == "" || sessionID == "" {
		return false, nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	previous, changed, err := set(ctx, accountID, sessionID, model, at)
	if err != nil || !changed {
		return false, err
	}
	ev := session.Doc{
		"hook_event_name": session.ModelChangedEventName,
		"session_id":      sessionID,
		"account_id":      accountID,
		"from":            previous,
		"to":              model,
		"source":          source,
		"at":              at,
		"created_at":      time.Now(),
	}
	if seq >= 0 {
		ev["seq"] = seq
	}
	return true, store.InsertHookEvent(ctx, ev)
}

// Lines observes the models the transcript lines name, in order, calling
// Observe only when a line names a model other than last (the model last
// seen for the session, "" at the start). It returns the model last seen,
// for the caller to pass next time. Named says which lines name one. A
// session the store does not have yet leaves last unchanged, so the next
// line tries again.
func Lines(ctx context.Context, store session.Store, accountID string, lines []session.TranscriptLine, last string) (string, error) {
	for _, l := range lines {
		model, at := Named(l)
		if model == "" || model == last {
			continue
		}
		if _, err := Observe(ctx, store, accountID, l.SessionID, model, l.Seq, at, SourceTranscript); err != nil {
			if errors.Is(err, session.ErrNotFound) {
				continue
			}
			return last, err
		}
		last = model
	}
	return last, nil
}

// Change is a model that a transcript line named, another than the one before.
type Change struct {
	Model string    `json:"model"`
	Seq   int       `json:"seq"`
	At    time.Time `json:"at"`
}

// Changes is what Lines would observe, for a caller that keeps it until Observe
// was able to record it.
func Changes(lines []session.TranscriptLine, last string) []Change {
	var out []Change
	for _, l := range lines {
		if model, at := Named(l); model != "" && model != last {
			out = append(out, Change{Model: model, Seq: l.Seq, At: at})
			last = model
		}
	}
	return out
}

// Named is the model that a transcript line names for its session, and the
// line's time; "" when it names none. A line that names another thread does
// not count: a fork made by copying holds its parent's usage records.
func Named(l session.TranscriptLine) (model string, at time.Time) {
	r := agentline.Decode(l.Agent, l.Seq, l.Line)
	if r.Model == "" || r.ThreadID != "" && r.ThreadID != l.SessionID {
		return "", time.Time{}
	}
	return r.Model, LineTime(session.Doc{"line": l.Line})
}

// EventModel is the model a decoded hook event names (the adapter reads it
// from the payload's model: a string, or an object with an id); "" when it
// names none.
func EventModel(ev *agenthook.Event) string {
	if ev == nil {
		return ""
	}
	return ev.Session.Model
}

// SampleModel is the model a status line sample (clued's own LimitsSampled
// record, which no adapter decodes) names in model.id; "" when it names none.
func SampleModel(sample session.Doc) string {
	if id, ok := sample.Map("model").String("id"); ok {
		return id
	}
	model, _ := sample.String("model")
	return model
}

// LineTime is the line's own timestamp, or the zero time.
func LineTime(d session.Doc) time.Time {
	if s, ok := d.Line().String("timestamp"); ok {
		if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return at
		}
	}
	return time.Time{}
}
