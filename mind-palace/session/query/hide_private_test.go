package query

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// wholeReads counts the reads of whole lines, and can make them fail or lose
// the lines from a seq on, as when they are deleted meanwhile.
type wholeReads struct {
	session.Store
	reads int
	fail  error
	gone  int
}

func (s *wholeReads) TranscriptLines(ctx context.Context, q session.LineQuery) ([]session.Doc, error) {
	if s.reads++; s.fail != nil {
		return nil, s.fail
	}
	lines, err := s.Store.TranscriptLines(ctx, q)
	for i, l := range lines {
		if s.gone > 0 && toInt(l["seq"]) >= s.gone {
			lines[i] = session.Doc{"seq": -1}
		}
	}
	return lines, err
}

// TestActivitiesWithoutPrivate: the activity of each line is what the line
// without its private spans says, in a transcript with gaps and of more lines
// than one read takes.
func TestActivitiesWithoutPrivate(t *testing.T) {
	ctx := context.Background()
	const lines, session1 = 2*wholeLines + 50, "s1"
	inner := memsession.New()
	var batch []session.TranscriptLine
	for i := range lines {
		text := fmt.Sprintf("reply %d", i)
		if i == 0 || i == lines-1 {
			text = "shown # <private>\ngit commit -m hidden\n</private>"
		}
		batch = append(batch, session.TranscriptLine{SessionID: session1, AccountID: "acc", Seq: 7 * i, Line: map[string]any{"type": "assistant", "message": map[string]any{
			"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": fmt.Sprint(i), "name": "Bash", "input": map[string]any{"command": text}}}}}})
	}
	for _, err := range []error{inner.UpsertSession(ctx, session.Session{SessionID: session1, AccountID: "acc"}), inner.UpsertTranscriptLines(ctx, batch)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	docs, err := inner.Unenriched(ctx, "transcript_lines", enrichers.ActivityKindName, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		a, err := enrichers.ActivityKind.Enrich(ctx, d, nil)
		if err == nil {
			err = inner.SetEnrichment(ctx, "transcript_lines", d["_id"], enrichers.ActivityKindName, a)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	st := &wholeReads{Store: inner}
	svc := &Service{Store: st, AccountID: "acc"}
	args := ActivitiesArgs{SessionID: session1, Limit: 500}
	as, err := svc.Activities(ctx, args)
	if err != nil || len(as) != lines || st.reads != 0 {
		t.Fatalf("%d activities, %d reads, %v", len(as), st.reads, err)
	}
	if first := as[0]; first.Kind != "commit" || first.Detail != "hidden" {
		t.Errorf("as it is stored: %+v", first)
	}
	args.WithoutPrivate = true
	public, err := svc.Activities(ctx, args)
	if err != nil || len(public) != lines || st.reads != 3 {
		t.Fatalf("%d activities, %d reads, %v", len(public), st.reads, err)
	}
	for i, a := range public {
		if i == 0 || i == lines-1 {
			if a.Kind != "bash" || a.Detail != "shown #" || a.ToolUseID != as[i].ToolUseID {
				t.Errorf("%d: %+v", i, a)
			}
		} else if a.Kind != as[i].Kind || a.Detail != as[i].Detail || a.Seq != as[i].Seq {
			t.Errorf("%d: %+v, want %+v", i, a, as[i])
		}
	}

	// The newest lines are read, and no others.
	args.Limit, st.reads = 10, 0
	if public, err = svc.Activities(ctx, args); err != nil || len(public) != 10 || st.reads != 1 {
		t.Errorf("%d activities, %d reads, %v", len(public), st.reads, err)
	}
	// Of a line that is gone nothing is known to be public.
	st.gone = 7 * (lines - 1)
	if public, err = svc.Activities(ctx, args); err != nil || len(public) != 9 {
		t.Errorf("%d activities, %v", len(public), err)
	}
	st.fail = errors.New("no answer")
	if _, err = svc.Activities(ctx, args); !errors.Is(err, st.fail) {
		t.Errorf("err = %v", err)
	}
}
