package mongosession_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/ingest"
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
)

func nested(n int) (v any) {
	for range n {
		v = []any{v}
	}
	return v
}

// impossible is events that no document can hold.
func impossible() map[string]session.Doc {
	return map[string]session.Doc{
		"nul":   {"tool_input": map[string]any{"a\x00b": 1}},
		"deep":  {"tool_input": nested(180)},
		"large": {"tool_response": strings.Repeat("x", 17<<20)},
	}
}

func TestMongoRefusesAnEventNoDocumentCanHold(t *testing.T) {
	ctx := context.Background()
	s := connected(t, &bytes.Buffer{})
	for name, ev := range impossible() {
		ev["session_id"] = "s1"
		if err := s.InsertHookEvent(ctx, ev); !errors.Is(err, session.ErrTooLarge) {
			t.Errorf("%s: err = %.300v, want ErrTooLarge", name, err)
		}
	}
	// 180 levels with the event itself are the most.
	if err := s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "tool_input": nested(179)}); err != nil {
		t.Errorf("179 levels in an event: %.300v", err)
	}
	// Around MongoDB's limit the event is stored or refused for good, whoever
	// finds it: this store, the driver or the server.
	refused := 0
	for size := 16<<20 - 100; size <= 16<<20; size += 10 {
		err := s.InsertHookEvent(ctx, session.Doc{"x": strings.Repeat("x", size)})
		if errors.Is(err, session.ErrTooLarge) {
			refused++
		} else if err != nil || refused > 0 {
			t.Errorf("%d bytes: err = %.300v after %d refusals", size, err, refused)
		}
	}
	if refused == 0 || refused == 11 {
		t.Errorf("%d of 11 sizes around the limit were refused", refused)
	}

	ended, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.InsertHookEvent(ended, session.Doc{"session_id": "s1"}); err == nil || errors.Is(err, session.ErrTooLarge) {
		t.Errorf("a write that was cut off: err = %v, want one that is not ErrTooLarge", err)
	}
}

// After one replay the good event is stored and the file is empty, with one
// line of the log for each of the others: on the store itself and through a
// server.
func TestAReplayDropsWhatMongoCannotHold(t *testing.T) {
	ctx := context.Background()
	for name, through := range map[string]func(t *testing.T, s *mongosession.Store) session.Store{
		"locally": func(_ *testing.T, s *mongosession.Store) session.Store { return s },
		"through a server": func(t *testing.T, s *mongosession.Store) session.Store {
			srv := httptest.NewServer(sessionapi.Handler(s, sessionapi.Options{Account: func(*http.Request) (string, bool) { return "acc", true }}))
			t.Cleanup(srv.Close)
			c, err := remote.New(session.Config{ServerURL: srv.URL, ServerToken: "t"})
			if err != nil {
				t.Fatal(err)
			}
			return remotesession.New(c)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := connected(t, &bytes.Buffer{})
			var logs bytes.Buffer
			svc := &ingest.Service{Store: through(t, s), AccountID: "acc", Timeout: time.Minute,
				Logger: slog.New(slog.NewTextHandler(&logs, nil)), WALPath: filepath.Join(t.TempDir(), "events.wal")}
			var file bytes.Buffer
			line := func(id string, ev session.Doc) {
				ev["session_id"], ev["hook_event_name"] = id, "PostToolUse"
				raw, err := json.Marshal(ev)
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(&file, "%s\n", raw)
			}
			for id, ev := range impossible() {
				line(id, ev)
			}
			line("good", session.Doc{})
			if err := os.WriteFile(svc.WALPath, file.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := svc.FlushWAL(ctx); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(svc.WALPath); err != nil || len(data) != 0 {
				t.Errorf("%d bytes are left in the file, %v", len(data), err)
			}
			for id := range impossible() {
				if n := strings.Count(logs.String(), "session_id="+id); n != 1 {
					t.Errorf("%d log lines for %s, want 1", n, id)
				}
			}
			if out := logs.String(); strings.Count(out, "\n") != 3 || len(out) > 2000 {
				t.Errorf("log = %.2000q, want three short lines", out)
			}
			evs, err := s.Unenriched(ctx, "hook_events", "none", 0)
			if err != nil {
				t.Fatal(err)
			}
			var got []any
			for _, ev := range evs {
				if ev["hook_event_name"] == "PostToolUse" {
					got = append(got, ev["session_id"])
				}
			}
			if fmt.Sprint(got) != "[good]" {
				t.Errorf("stored the events of %v, want good", got)
			}
		})
	}
}

// A replayed event finds its account and session in MongoDB, and an old one
// moves neither the live state nor last_seen of the session back.
func TestAReplayIntoMongo(t *testing.T) {
	ctx := context.Background()
	s := connected(t, &bytes.Buffer{}, mongosession.WithRestamp())
	svc := &ingest.Service{Store: s, AccountID: "acc", Logger: slog.New(slog.NewTextHandler(t.Output(), nil)), WALPath: filepath.Join(t.TempDir(), "events.wal")}
	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, step := range []struct {
		event string
		at    time.Time
	}{{"Stop", now.Add(-time.Hour)}, {"PreToolUse", now.Add(-2 * time.Hour)}} {
		p := svc.WALPath + ".1-1.event"
		if err := os.WriteFile(p, []byte(`{"session_id":"s1","hook_event_name":"`+step.event+`"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, step.at, step.at); err != nil {
			t.Fatal(err)
		}
		if err := svc.FlushWAL(ctx); err != nil {
			t.Fatal(err)
		}
		d, err := s.GetSession(ctx, "acc", "s1")
		if err != nil {
			t.Fatal(err)
		}
		if seen, _ := d["last_seen"].(time.Time); d["live_state"] != "waiting" || !seen.Equal(now.Add(-time.Hour)) {
			t.Errorf("after %s: live_state %v, last_seen %v; want waiting at %v", step.event, d["live_state"], d["last_seen"], now.Add(-time.Hour))
		}
	}
	evs, err := s.Unenriched(ctx, "hook_events", "none", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev["account_id"] != "acc" {
			t.Errorf("%v has the account %v", ev["hook_event_name"], ev["account_id"])
		}
	}
}
