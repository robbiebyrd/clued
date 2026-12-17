package remotesession_test

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
)

type eventLog struct {
	mu  sync.Mutex
	got []string
}

func (l *eventLog) Publish(e events.CloudEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, events.Short(e.Type))
}

func (l *eventLog) n() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.got)
}

// A replayed write crosses the session transport as a replay: the server's
// event decorator publishes nothing for it, and a live write still publishes.
func TestReplayCrossesTheTransport(t *testing.T) {
	log := &eventLog{}
	backing := sessionevents.Wrap(memsession.New(), log, sessionevents.Options{CoalesceWindow: time.Millisecond})
	t.Cleanup(func() { _ = backing.Close(ctx) })
	h := auth.Middleware(stubSource{})(sessionapi.Handler(backing, sessionapi.Options{Account: accountFromContext}))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := remote.New(session.Config{ServerURL: srv.URL, ServerToken: tokenPrefix + "acc"})
	if err != nil {
		t.Fatal(err)
	}
	st := remotesession.New(c)
	if err := st.UpsertSession(ctx, session.Session{SessionID: "s1", GitOrigin: "https://github.com/o/r.git", LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	write := func(c context.Context) {
		t.Helper()
		if err := st.UpsertTranscriptLines(c, []session.TranscriptLine{{SessionID: "s1", Seq: 0, Line: map[string]any{"type": "user"}}}); err != nil {
			t.Fatal(err)
		}
		if err := st.SetSessionMeta(c, "", "s1", session.Doc{"title": "t"}); err != nil {
			t.Fatal(err)
		}
	}
	write(session.WithReplay(ctx))
	time.Sleep(50 * time.Millisecond) // past the coalescing window
	if n := log.n(); n != 0 {
		t.Fatalf("a replay published %v", log.got)
	}
	write(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for log.n() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := log.n(); n != 2 {
		t.Fatalf("a live write published %v, want session.updated and transcript.lines_appended", log.got)
	}
}
