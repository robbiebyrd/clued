package remotesession_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest/remotetest"
)

func seededLines(t *testing.T, st session.Store, n, size int) {
	t.Helper()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: defaultAccount, LastSeen: time.Now()}))
	var lines []session.TranscriptLine
	for i := range n {
		lines = append(lines, session.TranscriptLine{SessionID: "s1", Seq: i, AccountID: defaultAccount, Line: map[string]any{"text": strings.Repeat("x", size)}})
	}
	must(st.UpsertTranscriptLines(ctx, lines))
}

// TestAPageThatTakesTooLong: whatever the size of the lines or events and the
// time of a request, all of them come, and with far fewer requests than one for
// each. A busy machine needs more than an idle one, so atMost is no close limit.
func TestAPageThatTakesTooLong(t *testing.T) {
	const perSecond, limit = 4 << 20, 300 * time.Millisecond // 1.2 MB a request
	for _, c := range []struct {
		name                  string
		n, long, size, atMost int // the first long ones have the size
	}{
		{"many lines", 600, 600, 10000, 200},
		{"two neighbours do not fit", 4, 4, 800_000, 20},
		{"one does not fit", 300, 1, 1_500_000, 100},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := memsession.New()
			seededLines(t, st, c.n, 1)
			seededLines(t, st, c.long, c.size)
			for i := range c.n {
				size := 1
				if i < c.long {
					size = c.size
				}
				if err := st.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": defaultAccount, "seq": i, "text": strings.Repeat("x", size), "created_at": time.Unix(int64(i), 0)}); err != nil {
					t.Fatal(err)
				}
			}
			for _, list := range []string{session.ListTranscript, session.ListHookEvents} {
				srv := remotetest.New(t, st, defaultAccount)
				srv.BytesPerSecond = perSecond
				full, err := srv.Store(limit).FullSession(ctx, defaultAccount, "s1", list)
				if err != nil {
					t.Fatalf("%s: %v", list, err)
				}
				for i, d := range full.Docs(list) {
					if d["seq"] != i {
						t.Fatalf("%s: place %d has seq %v", list, i, d["seq"])
					}
				}
				if n := len(full.Docs(list)); n != c.n {
					t.Errorf("%s: %d, want %d", list, n, c.n)
				}
				if n := len(srv.Requests()); n > c.atMost {
					t.Errorf("%s: %d requests, want at most %d", list, n, c.atMost)
				}
			}
		})
	}
}

// TestAServerThatNeverAnswers costs three time limits, not one for each size
// of a page.
func TestAServerThatNeverAnswers(t *testing.T) {
	for _, list := range []string{session.ListTranscript, session.ListHookEvents} {
		srv := remotetest.New(t, memsession.New(), defaultAccount)
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		var requests atomic.Int32
		srv.Before = func(r *http.Request) {
			if list == session.ListTranscript && !strings.HasSuffix(r.URL.Path, "/query") && requests.Load() == 0 {
				return // it stops with the first page
			}
			requests.Add(1)
			<-stop
		}
		within, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if list == session.ListTranscript {
			seededLines(t, srv.Store(0), 1, 1)
		}
		_, err := srv.Store(40*time.Millisecond).FullSession(within, defaultAccount, "s1", list)
		if !errors.Is(err, context.DeadlineExceeded) || within.Err() != nil {
			t.Errorf("%s: %v", list, err)
		}
		if n := requests.Load(); n > 3 {
			t.Errorf("%s: %d requests", list, n)
		}
	}
}

// vanishing is a store whose first line goes away before every read of lines.
type vanishing struct {
	session.Store
	reads atomic.Int32
}

func (v *vanishing) TranscriptLines(_ context.Context, q session.LineQuery) ([]session.Doc, error) {
	first := int(v.reads.Add(1)) + q.Offset
	page := make([]session.Doc, q.Limit)
	for i := range page {
		page[i] = session.Doc{"seq": first + i, "line": map[string]any{}}
	}
	return page, nil
}

// TestLinesThatKeepGoingAway: the pages never agree, so that the transcript is
// read as one answer in the end.
func TestLinesThatKeepGoingAway(t *testing.T) {
	for _, old := range []bool{false, true} {
		st := &vanishing{Store: memsession.New()}
		seededLines(t, st, 5, 1)
		srv := remotetest.New(t, st, defaultAccount)
		srv.Old = old
		within, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		full, err := srv.Store(0).FullSession(within, defaultAccount, "s1", session.ListTranscript)
		if err != nil || len(full.Docs(session.ListTranscript)) != 5 {
			t.Errorf("a server from before the parts %v: %d lines, %v", old, len(full.Docs(session.ListTranscript)), err)
		}
		if n := st.reads.Load(); n > 30 {
			t.Errorf("a server from before the parts %v: %d pages", old, n)
		}
	}
}

// TestAnOldServersWholeSession may take longer than the client's time limit,
// and holds only the lists asked for.
func TestAnOldServersWholeSession(t *testing.T) {
	st := memsession.New()
	seededLines(t, st, 10, 20000)
	srv := remotetest.New(t, st, defaultAccount)
	srv.Old, srv.BytesPerSecond = true, 1<<20
	for _, lists := range [][]string{{session.ListBlobs}, {session.ListHookEvents, session.ListBlobs}} {
		full, err := srv.Store(80*time.Millisecond).FullSession(ctx, defaultAccount, "s1", lists...)
		if err != nil {
			t.Fatalf("%v: %v", lists, err)
		}
		for _, list := range session.FullLists {
			if _, has := full[list]; has != slices.Contains(lists, list) {
				t.Errorf("%v: %s is there: %v", lists, list, has)
			}
		}
	}
}

// samePage is a store whose pages of hook events name the same next one.
type samePage struct{ session.Store }

func (samePage) HookEvents(context.Context, session.HookEventQuery) (session.HookEventPage, error) {
	return session.HookEventPage{Events: []session.Doc{{"n": 1}}, Next: "same"}, nil
}

func TestTheSamePageTwiceIsAnError(t *testing.T) {
	st := samePage{memsession.New()}
	seededLines(t, st, 1, 1)
	within, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, err := remotetest.New(t, st, defaultAccount).Store(0).FullSession(within, defaultAccount, "s1", session.ListHookEvents)
	if err == nil || !strings.Contains(err.Error(), "same page") {
		t.Errorf("err = %v", err)
	}
}

// TestWhatHasNoPartsGetsMoreTime: one subagent and the blobs come in one answer
// each, which may take longer than the client's time limit.
func TestWhatHasNoPartsGetsMoreTime(t *testing.T) {
	st := memsession.New()
	seededLines(t, st, 1, 1)
	var lines []session.SubagentLine
	for i := range 20 {
		lines = append(lines, session.SubagentLine{SessionID: "s1", SubagentID: "a", Seq: i, AccountID: defaultAccount, Line: map[string]any{"text": strings.Repeat("x", 20000)}})
	}
	if err := st.UpsertSubagentLines(ctx, lines); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertBlob(ctx, session.Blob{SessionID: "s1", AccountID: defaultAccount, BlobType: "tool-result", Name: "b", Content: strings.Repeat("x", 400000), Encoding: "utf8"}); err != nil {
		t.Fatal(err)
	}
	srv := remotetest.New(t, st, defaultAccount)
	srv.BytesPerSecond = 1 << 20
	client := srv.Store(150 * time.Millisecond)
	if full, err := client.FullSession(ctx, defaultAccount, "s1", session.ListSubagents); err != nil || len(full.Docs(session.ListSubagents)) != 20 {
		t.Errorf("the subagent: %d lines, %v", len(full.Docs(session.ListSubagents)), err)
	}
	if blobs, err := client.Blobs(ctx, defaultAccount, "s1"); err != nil || len(blobs) != 1 {
		t.Errorf("%d blobs, %v", len(blobs), err)
	}
}

// TestASessionForgottenDuringTheRead ends with no lines, as one read after it
// would.
func TestASessionForgottenDuringTheRead(t *testing.T) {
	st := memsession.New()
	seededLines(t, st, 1700, 10)
	srv := remotetest.New(t, st, defaultAccount)
	requests := 0
	srv.Before = func(r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/transcript-lines/query") {
			return
		}
		if requests++; requests == 3 {
			if _, err := st.DeleteSessions(ctx, session.ForgetQuery{AccountID: defaultAccount, SessionIDs: []string{"s1"}}); err != nil {
				t.Error(err)
			}
		}
	}
	full, err := srv.Store(0).FullSession(ctx, defaultAccount, "s1", session.ListTranscript)
	if err != nil || len(full.Docs(session.ListTranscript)) != 0 {
		t.Errorf("%d lines, %v", len(full.Docs(session.ListTranscript)), err)
	}
}

// TestASubagentOfAnotherProgram: the server answers no request that names its
// id, so its lines come from the full session.
func TestASubagentOfAnotherProgram(t *testing.T) {
	st := memsession.New()
	seededLines(t, st, 1, 1)
	for _, id := range []string{"a/b", "c"} {
		if err := st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: id, AccountID: defaultAccount, Line: map[string]any{}}); err != nil {
			t.Fatal(err)
		}
	}
	want, err := st.FullSession(ctx, defaultAccount, "s1", session.ListSubagents)
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range []bool{false, true} {
		srv := remotetest.New(t, st, defaultAccount)
		srv.Old = old
		full, err := srv.Store(0).FullSession(ctx, defaultAccount, "s1", session.ListSubagents)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(full.Docs(session.ListSubagents))
		if want, _ := json.Marshal(want.Docs(session.ListSubagents)); string(got) != string(want) {
			t.Errorf("a server from before the parts %v: %s, want %s", old, got, want)
		}
	}
}
