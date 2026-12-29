package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
)

// lateRecord is a service like the daemon's, whose git lookup, and with it the
// first record of a session, waits for release.
type lateRecord struct {
	*Service
	inner   session.Store // without the exclusion
	release func()        // returns when all bookkeeping is done
}

func newLateRecord(t *testing.T, inner session.Store) *lateRecord {
	t.Helper()
	st, err := redact.FromConfig(inner, session.Config{ExcludePaths: []string{"/secret"}}, redact.OnePerson())
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	svc, _ := newService(t, st, logs)
	svc.Links = &links.Scanner{}
	held := make(chan struct{})
	svc.Git = func(_ context.Context, cwd string) (string, string) {
		<-held
		return "https://github.com/test/of-" + strings.ReplaceAll(cwd[1:], "/", "-") + ".git", "main"
	}
	var bg sync.WaitGroup
	svc.Detach = func(run func(ctx context.Context)) { bg.Go(func() { run(context.Background()) }) }
	open := sync.OnceFunc(func() { close(held) })
	l := &lateRecord{Service: svc, inner: inner, release: func() { open(); bg.Wait() }}
	t.Cleanup(func() {
		l.release()
		if out := logs.String(); out != "" {
			t.Errorf("unexpected log output:\n%s", out)
		}
	})
	return l
}

// at sends an event from the folder, none for "".
func (l *lateRecord) at(t *testing.T, kind, cwd string, more session.Doc) {
	t.Helper()
	ev := session.Doc{"session_id": "s1", "hook_event_name": kind, "transcript_path": "/transcripts" + cwd + "/s1.jsonl", "clued_agent": "claude-code"}
	if cwd != "" {
		ev["cwd"] = cwd
	}
	for k, v := range more {
		ev[k] = v
	}
	if _, err := l.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
}

// kinds are the names of the stored events.
func (l *lateRecord) kinds(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, ev := range hookEvents(t, l.inner) {
		name, _ := ev.String("hook_event_name")
		out = append(out, name)
	}
	return out
}

func remoteStore(t *testing.T, over session.Store) session.Store {
	t.Helper()
	srv := httptest.NewServer(sessionapi.Handler(over, sessionapi.Options{Account: func(*http.Request) (string, bool) { return testAccount, true }}))
	t.Cleanup(srv.Close)
	c, err := remote.New(session.Config{ServerURL: srv.URL, ServerToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	return remotesession.New(c)
}

// The record of a session is stored after its first event. An event from an
// excluded folder in between does not take it away, and nothing of that event,
// or of one after it, gets into it.
func TestASessionThatEntersAnExcludedFolderAtOnceHasItsRecord(t *testing.T) {
	for name, remote := range map[string]bool{"local": false, "remote": true} {
		t.Run(name, func(t *testing.T) {
			backing := memsession.New()
			l := newLateRecord(t, backing)
			if remote {
				l = newLateRecord(t, remoteStore(t, backing))
				l.inner = backing
			}
			l.at(t, "SessionStart", "/work", nil)
			first := hookEvents(t, backing)[0]["created_at"].(time.Time)
			l.at(t, "PermissionRequest", "/secret/x", session.Doc{"prompt": "see https://github.com/o/r/pull/7", MemoryOffField: "off"})
			l.at(t, "UserPromptSubmit", "/work", session.Doc{"prompt": "see https://github.com/o/r/pull/8"})
			if sessionDoc(backing, "s1") != nil {
				t.Fatal("the record is stored before its git lookup is over")
			}
			l.release()
			if got := l.kinds(t); !reflect.DeepEqual(got, []string{"SessionStart"}) {
				t.Errorf("events = %v, want only the one before the folder", got)
			}
			doc := sessionDoc(backing, "s1")
			if doc == nil {
				t.Fatal("the session has no record")
			}
			for _, f := range []string{"last_seen", "started_at"} {
				if at, _ := doc[f].(time.Time); !at.Equal(first) {
					t.Errorf("%s = %v, want the time of the first event, %v", f, doc[f], first)
				}
				delete(doc, f)
			}
			if doc["host"] == nil {
				t.Error("the record has no host")
			}
			delete(doc, "host")
			delete(doc, "_id")
			want := session.Doc{
				"session_id": "s1", "account_id": testAccount, "cwd": "/work", "transcript_path": "/transcripts/work/s1.jsonl",
				"git_origin": "https://github.com/test/of-work.git", "git_branch": "main", "project_slug": "github.com__test__of-work",
			}
			if !reflect.DeepEqual(doc, want) {
				t.Errorf("record = %v\nwant %v", doc, want)
			}
			// It was the only one: a later write stays out.
			l.at(t, "Stop", "/work", nil)
			l.release()
			if again := sessionDoc(backing, "s1"); again["live_state"] != nil || !again["last_seen"].(time.Time).Equal(first) {
				t.Errorf("the record changed: %v", again)
			}
		})
	}
}

// Of a session that began in the folder nothing is stored, also not later.
func TestASessionThatBeganInAnExcludedFolderHasNoRecord(t *testing.T) {
	l := newLateRecord(t, memsession.New())
	l.at(t, "SessionStart", "/secret/x", nil)
	l.at(t, "UserPromptSubmit", "/work", nil)
	l.release()
	l.at(t, "Stop", "/work", nil)
	l.release()
	if doc := sessionDoc(l.inner, "s1"); doc != nil {
		t.Errorf("record = %v", doc)
	}
	if got := l.kinds(t); len(got) != 0 {
		t.Errorf("events = %v", got)
	}
}

// A record that an earlier process stored is not the session's first one any
// more, and stays as it is.
func TestAStoredRecordOfASessionThatEntersAnExcludedFolderStays(t *testing.T) {
	inner := memsession.New()
	then := time.Now().Add(-time.Hour)
	if err := inner.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: testAccount, Cwd: "/before", LastSeen: then}); err != nil {
		t.Fatal(err)
	}
	before := sessionDoc(inner, "s1")
	l := newLateRecord(t, inner)
	l.at(t, "UserPromptSubmit", "/work", nil)
	l.at(t, "PostToolUse", "/secret", nil)
	l.release()
	if after := sessionDoc(inner, "s1"); !reflect.DeepEqual(after, before) {
		t.Errorf("record = %v, want %v", after, before)
	}
}

// Whichever of two events at the same time is first, a record is that of the one
// from outside the folder, whole.
func TestTwoEventsAtOnceOfWhichOneIsFromAnExcludedFolder(t *testing.T) {
	for range 200 {
		l := newLateRecord(t, memsession.New())
		var both sync.WaitGroup
		both.Go(func() { l.at(t, "PreToolUse", "/work", nil) })
		both.Go(func() { l.at(t, "PostToolUse", "/secret", nil) })
		both.Wait()
		l.release()
		events, doc := l.kinds(t), sessionDoc(l.inner, "s1")
		if len(events) > 0 && events[0] != "PreToolUse" || len(events) > 1 {
			t.Fatalf("events = %v", events)
		}
		if doc != nil && (doc["cwd"] != "/work" || doc["transcript_path"] != "/transcripts/work/s1.jsonl" || doc["git_origin"] != "https://github.com/test/of-work.git" || doc["live_state"] != nil) {
			t.Fatalf("record = %v", doc)
		}
	}
}
