package remotesession_test

import (
	"encoding/json"
	"net/http"
	"strings"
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

// TestAPageThatTakesTooLongIsHalved: 600 lines of 20 KB, of which 2 MB come in
// the time a request has.
func TestAPageThatTakesTooLongIsHalved(t *testing.T) {
	st := memsession.New()
	seededLines(t, st, 600, 20000)
	srv := remotetest.New(t, st, defaultAccount)
	srv.BytesPerSecond = 4 << 20
	full, err := srv.Store(500*time.Millisecond).FullSession(ctx, defaultAccount, "s1", session.ListTranscript)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range full.Docs(session.ListTranscript) {
		if l["seq"] != i {
			t.Fatalf("line %d has seq %v", i, l["seq"])
		}
	}
	if n := len(full.Docs(session.ListTranscript)); n != 600 {
		t.Errorf("%d lines, want 600", n)
	}
}

// TestWhatHasNoPartsGetsMoreTime: one subagent and the blobs come in one answer
// each, which may take longer than the client's time limit.
func TestWhatHasNoPartsGetsMoreTime(t *testing.T) {
	st := memsession.New()
	seededLines(t, st, 1, 1)
	var lines []session.SubagentLine
	for i := range 40 {
		lines = append(lines, session.SubagentLine{SessionID: "s1", SubagentID: "a", Seq: i, AccountID: defaultAccount, Line: map[string]any{"text": strings.Repeat("x", 20000)}})
	}
	if err := st.UpsertSubagentLines(ctx, lines); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertBlob(ctx, session.Blob{SessionID: "s1", AccountID: defaultAccount, BlobType: "tool-result", Name: "b", Content: strings.Repeat("x", 800000), Encoding: "utf8"}); err != nil {
		t.Fatal(err)
	}
	srv := remotetest.New(t, st, defaultAccount)
	srv.BytesPerSecond = 1 << 20
	client := srv.Store(300 * time.Millisecond)
	if full, err := client.FullSession(ctx, defaultAccount, "s1", session.ListSubagents); err != nil || len(full.Docs(session.ListSubagents)) != 40 {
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
