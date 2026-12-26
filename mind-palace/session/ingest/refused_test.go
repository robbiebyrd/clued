package ingest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// pickyInserts is a store that answers some session ids with an error.
type pickyInserts struct {
	session.Store
	errs map[string]error
}

func (p pickyInserts) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	id, _ := ev.String("session_id")
	if err := p.errs[id]; err != nil {
		return err
	}
	return p.Store.InsertHookEvent(ctx, ev)
}

// An event that no document can hold is dropped, by the first insert and by
// the replay, with one line that has its session and name and no content.
// Every other failure keeps the event.
func TestAnEventThatCannotBeStoredIsDropped(t *testing.T) {
	mem := memsession.New()
	store := pickyInserts{mem, map[string]error{
		"never": fmt.Errorf("%w: the key secret-key", session.ErrTooLarge),
		"down":  errors.New("store down"),
	}}
	event := func(id string) session.Doc {
		return session.Doc{"session_id": id, "hook_event_name": "PostToolUse", "tool_response": "secret-content"}
	}
	oneLine := func(logs *syncBuffer) {
		t.Helper()
		out := logs.String()
		if strings.Count(out, "\n") != 1 || !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "session_id=never") || !strings.Contains(out, "event=PostToolUse") || strings.Contains(out, "secret") {
			t.Errorf("log = %q, want one error with the session and the event's name, and no content", out)
		}
		logs.Reset()
	}

	logs := &syncBuffer{}
	svc, _ := newService(t, store, logs)
	if _, err := svc.Handle(context.Background(), event("never")); err != nil {
		t.Errorf("Handle: %v, want no error: the event is dealt with", err)
	}
	oneLine(logs)
	if data, _ := os.ReadFile(svc.WALPath); len(data) != 0 {
		t.Errorf("the event waits: %q", data)
	}

	for _, id := range []string{"never", "down", "good"} {
		if err := svc.AppendWAL(event(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.FlushWAL(context.Background()); err != nil {
		t.Fatal(err)
	}
	oneLine(logs)
	if n := stored(t, mem); n["good"] != 1 || len(n) != 1 {
		t.Errorf("stored %v, want the good event", n)
	}
	data, _ := os.ReadFile(svc.WALPath)
	if s := string(data); strings.Count(s, "\n") != 1 || !strings.Contains(s, `"down"`) {
		t.Errorf("the file holds %q, want only the event of the store that is down", s)
	}
}
