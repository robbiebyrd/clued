package sessionapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

// ownRoutes serves st with the redacting store and the line records over it, as a server does.
func ownRoutes(t *testing.T, st session.Store) http.Handler {
	t.Helper()
	wrapped, err := redact.FromConfig(linestore.Wrap(st), session.Config{ExcludePaths: []string{"/excluded"}})
	if err != nil {
		t.Fatal(err)
	}
	return Handler(wrapped, Options{Account: headerAccount, TranscriptLines: true})
}

// Every write route, called by another account with the owner's ids, leaves
// the owner's documents as they are and answers what an accepted write
// answers.
func TestWritesNeverChangeAnotherAccountsDocuments(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		h := ownRoutes(t, st)
		line := func(sid string, seq int, by string) session.TranscriptLine {
			return session.TranscriptLine{SessionID: sid, Seq: seq, Line: map[string]any{"type": "user", "by": by}}
		}
		sub := func(sid string, seq int, by string) session.SubagentLine {
			return session.SubagentLine{SessionID: sid, SubagentID: "ag", Seq: seq, Line: map[string]any{"type": "user", "by": by}}
		}
		blob := func(sid, by string) session.Blob {
			return session.Blob{SessionID: sid, BlobType: "tool-result", Name: "n", Content: by, Encoding: "utf8"}
		}
		codex := map[string]any{"type": "turn_context", "payload": map[string]any{"cwd": "/a", "model": "gpt-a"}}
		const codexText = `{ "type":"turn_context", "payload":{ "model":"gpt-a", "cwd":"/a" } }`
		putSession(t, h, accountA, session.Session{SessionID: "s1", Cwd: "/a", GitOrigin: "git@github.com:a/a.git", LastSeen: t0})
		mustOK(t, h, accountA, "POST", "/sessions/s1/meta", map[string]any{"fields": map[string]any{"title": "a title"}}, nil)
		mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{line("s1", 0, "a"),
			{SessionID: "s1", Seq: 1, Line: codex, Agent: session.AgentCodex, Cwd: "/a", Original: codexText, OriginalBytes: 40}}, nil)
		mustOK(t, h, accountA, "PUT", "/subagent-lines", []session.SubagentLine{sub("s1", 0, "a"),
			{SessionID: "s1", SubagentID: "ag", Seq: 1, Line: codex, Agent: session.AgentCodex, Cwd: "/a", Original: codexText}}, nil)
		mustOK(t, h, accountA, "PUT", "/blobs", blob("s1", "a"), nil)
		snapshot := func() string {
			_, env := call(t, h, accountA, "GET", "/sessions/s1/full", nil)
			_, blobs := call(t, h, accountA, "POST", "/blobs/query", map[string]any{"session_id": "s1"})
			// The model is in the line's record, which no route returns.
			_, model := call(t, h, accountA, "POST", "/transcript-lines/last-model", map[string]any{"session_id": "s1"})
			_, texts := call(t, h, accountA, "POST", "/transcript-lines/originals", map[string]any{"sessionId": "s1"})
			_, subTexts := call(t, h, accountA, "POST", "/transcript-lines/originals", map[string]any{"sessionId": "s1", "subagentId": "ag"})
			return string(env.Result) + string(blobs.Result) + string(model.Result) + string(texts.Result) + string(subTexts.Result)
		}
		before := snapshot()
		if strings.Count(before, `\"model\":\"gpt-a\"`) != 2 {
			t.Fatalf("the owner does not read the two original texts: %s", before)
		}

		for _, w := range []struct {
			method, path string
			body         any
			want         string
		}{
			{"PUT", "/sessions", session.Session{SessionID: "s1", Cwd: "/b", LastSeen: t0}, `{"session_id":"s1"}`},
			{"PUT", "/transcript-lines", []session.TranscriptLine{line("s2", 0, "b"), line("s1", 0, "b"), line("s2", 1, "b")}, `{"originals":0,"upserted":3}`},
			{"PUT", "/subagent-lines", []session.SubagentLine{sub("s2", 0, "b"), sub("s1", 0, "b"), sub("s2", 1, "b")}, `{"originals":0,"upserted":3}`},
			{"PUT", "/subagent-lines", sub("s1", 0, "b"), `{"originals":0,"upserted":1}`},
			// Over a line of the other agent, each way.
			{"PUT", "/transcript-lines", []session.TranscriptLine{line("s1", 1, "b"), {SessionID: "s1", Seq: 0, Line: codex, Agent: session.AgentCodex, Cwd: "/b", Original: "{}"}}, `{"originals":1,"upserted":2}`},
			{"PUT", "/subagent-lines", []session.SubagentLine{sub("s1", 1, "b"), {SessionID: "s1", SubagentID: "ag", Seq: 0, Line: codex, Agent: session.AgentCodex, Cwd: "/b", Original: "{}"}}, `{"originals":1,"upserted":2}`},
			{"POST", "/transcript-lines/originals", map[string]any{"sessionId": "s1"}, `[]`},
			{"POST", "/transcript-lines/originals", map[string]any{"sessionId": "s1", "subagentId": "ag", "AccountID": accountA}, `[]`},
			{"POST", "/transcript-lines/last-model", map[string]any{"session_id": "s1"}, `""`},
			// A folder that is excluded marks the session for the sender alone.
			{"PUT", "/transcript-lines", []session.TranscriptLine{{SessionID: "s1", Seq: 9, Line: codex, Agent: session.AgentCodex, Cwd: "/excluded", Original: "{}"}}, `{"originals":1,"upserted":1}`},
			{"PUT", "/blobs", blob("s1", "b"), `{"upserted":1}`},
			{"POST", "/sessions/s1/touch", map[string]any{"at": t0}, `{"session_id":"s1"}`},
			{"POST", "/sessions/s1/git", map[string]any{"origin": "git@github.com:b/b.git", "branch": "b"}, `{"session_id":"s1"}`},
			{"POST", "/sessions/delete", map[string]any{"sessionIds": []string{"s1"}}, `{"sessions":["s1"],"documents":0}`},
		} {
			status, env := call(t, h, accountB, w.method, w.path, w.body)
			var got bytes.Buffer
			if err := json.Compact(&got, env.Result); err != nil {
				t.Fatal(err)
			}
			if status != http.StatusOK || got.String() != w.want {
				t.Errorf("%s %s = %d %s, want 200 %s", w.method, w.path, status, got.String(), w.want)
			}
		}
		if after := snapshot(); after != before {
			t.Errorf("the owner's session changed:\n%s\nwant\n%s", after, before)
		}
		mustFail(t, h, accountB, "GET", "/sessions/s1", nil, http.StatusNotFound, KindNotFound)
		mustFail(t, h, accountB, "GET", "/sessions/s1/full", nil, http.StatusNotFound, KindNotFound)
		if got := docsOf(t, h, accountB, "POST", "/transcript-lines/query", map[string]any{"sessionId": "s1"}); len(got) != 0 {
			t.Errorf("the other account reads %v", got)
		}
		if got := docsOf(t, h, accountB, "POST", "/transcript-lines/query", map[string]any{"sessionId": "s2"}); len(got) != 2 {
			t.Errorf("the batch's other lines: %d stored, want 2", len(got))
		}
		mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{line("s1", 9, "a")}, nil)
		if got := docsOf(t, h, accountA, "POST", "/transcript-lines/query", map[string]any{"sessionId": "s1"}); len(got) != 3 {
			t.Errorf("the owner has %d lines after another account's excluded one, want 3", len(got))
		}
	})
}

// Lines, subagent lines and blobs another account sends for the owner's
// session before the owner has written them do not take their keys.
func TestTheOwnersLaterWritesAreStored(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		h := ownRoutes(t, st)
		writes := func(account, by string, from, to int) {
			t.Helper()
			var lines []session.TranscriptLine
			var subs []session.SubagentLine
			for seq := from; seq < to; seq++ {
				lines = append(lines, session.TranscriptLine{SessionID: "s1", Seq: seq, Line: map[string]any{"type": "user", "by": by}})
				subs = append(subs, session.SubagentLine{SessionID: "s1", SubagentID: "ag", Seq: seq, Line: map[string]any{"type": "user", "by": by}})
			}
			var got struct{ Upserted int }
			mustOK(t, h, account, "PUT", "/transcript-lines", lines, &got)
			if got.Upserted != to-from {
				t.Errorf("upserted = %d, want what was sent: %d", got.Upserted, to-from)
			}
			mustOK(t, h, account, "PUT", "/subagent-lines", subs, nil)
			mustOK(t, h, account, "PUT", "/blobs", session.Blob{SessionID: "s1", BlobType: "tool-result", Name: fmt.Sprint("n", from), Content: by, Encoding: "utf8"}, nil)
		}
		putSession(t, h, accountA, session.Session{SessionID: "s1", Cwd: "/a", LastSeen: t0})
		writes(accountA, "a", 0, 2)
		writes(accountB, "b", 0, 400)
		writes(accountB, "b", 2, 3)
		writes(accountA, "a", 2, 4)

		ctx := context.Background()
		for account, want := range map[string]int{accountA: 4, accountB: 0} {
			n, err := st.CountTranscriptLines(ctx, account, "s1")
			if err != nil || n != want {
				t.Errorf("%s has %d lines (%v), want %d", account, n, err, want)
			}
			subs, err := st.SubagentLines(ctx, account, "s1", "ag")
			if err != nil || len(subs) != want {
				t.Errorf("%s has %d subagent lines (%v), want %d", account, len(subs), err, want)
			}
			blobs, err := st.Blobs(ctx, account, "s1")
			if err != nil || len(blobs) != want/2 {
				t.Errorf("%s has %d blobs (%v), want %d", account, len(blobs), err, want/2)
			}
		}
	})
}

// An account that names another's session under a path the server excludes
// does not make the server drop the owner's later writes.
func TestAnExclusionIsTheAccountsOwn(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		h := ownRoutes(t, st)
		mustOK(t, h, accountB, "PUT", "/sessions", session.Session{SessionID: "s1", Cwd: "/excluded", LastSeen: t0}, nil)
		mustOK(t, h, accountB, "POST", "/hook-events", []session.Doc{{"session_id": "s1", "cwd": "/excluded", "hook_event_name": "Stop"}}, nil)

		putSession(t, h, accountA, session.Session{SessionID: "s1", Cwd: "/a", LastSeen: t0})
		mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{{SessionID: "s1", Line: map[string]any{"type": "user"}}}, nil)
		var got session.Doc
		mustOK(t, h, accountA, "GET", "/sessions/s1", nil, &got)
		if got["cwd"] != "/a" {
			t.Errorf("the owner's session = %v", got)
		}
		if lines := docsOf(t, h, accountA, "POST", "/transcript-lines/query", map[string]any{"sessionId": "s1"}); len(lines) != 1 {
			t.Errorf("the owner's lines: %d stored, want 1", len(lines))
		}
	})
}

// What a write answers does not depend on whose session it names: one that is
// free, one of the account and one of another account look the same, so the
// answer tells the client that the server took the texts, and nothing else.
func TestTheAnswerTellsNothingOfAnotherAccountsSession(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		h := ownRoutes(t, st)
		putSession(t, h, accountA, session.Session{SessionID: "theirs", LastSeen: t0})
		putSession(t, h, accountB, session.Session{SessionID: "own", LastSeen: t0})
		codex := map[string]any{"type": "turn_context"}
		for _, path := range []string{"/transcript-lines", "/subagent-lines"} {
			answers := map[string]string{}
			for _, sid := range []string{"free", "own", "theirs"} {
				var lines []session.SubagentLine
				for seq, text := range []string{"{}", "", "{}"} {
					lines = append(lines, session.SubagentLine{SessionID: sid, SubagentID: "ag", Seq: seq, Line: codex, Agent: session.AgentCodex, Cwd: "/b", Original: text})
				}
				status, env := call(t, h, accountB, "PUT", path, lines)
				var answer bytes.Buffer
				if err := json.Compact(&answer, env.Result); err != nil {
					t.Fatal(err)
				}
				answers[sid] = fmt.Sprint(status, answer.String())
			}
			const want = `200{"originals":2,"upserted":3}`
			for sid, got := range answers {
				if got != want {
					t.Errorf("PUT %s, session %s = %s, want %s", path, sid, got, want)
				}
			}
		}
	})
}

// A line that is too large is one by its content alone, so the answer that
// names it does not tell either whose session it was, and a line that is left
// out as another account's is not in it.
func TestARefusalTellsNothingOfAnotherAccountsSession(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		big := map[string]any{"type": "user", "text": strings.Repeat("x", 5000)}
		if _, mongo := st.(*mongosession.Store); mongo {
			// Below the 16 MiB of a request, and above those of a document: a
			// number of a list takes two bytes there and 16 here.
			big = map[string]any{"type": "user", "text": strings.Repeat("x", 15<<20), "numbers": make([]int, 120_000)}
		} else {
			st = sessiontest.WithLineLimit(st, 4096)
		}
		h := ownRoutes(t, st)
		putSession(t, h, accountA, session.Session{SessionID: "theirs", LastSeen: t0})
		putSession(t, h, accountA, session.Session{SessionID: "theirs, with lines", LastSeen: t0})
		putSession(t, h, accountB, session.Session{SessionID: "own", LastSeen: t0})
		small := map[string]any{"type": "user"}
		for _, path := range []string{"/transcript-lines", "/subagent-lines"} {
			batch := func(sid string, line any) []session.SubagentLine {
				var lines []session.SubagentLine
				for seq := range 3 {
					lines = append(lines, session.SubagentLine{SessionID: sid, SubagentID: "ag", Seq: seq, Line: small})
				}
				lines[1].Line = line
				return lines
			}
			mustOK(t, h, accountA, "PUT", path, batch("theirs, with lines", small), nil)
			for _, sid := range []string{"free", "own", "theirs", "theirs, with lines"} {
				status, env := call(t, h, accountB, "PUT", path, batch(sid, big))
				if status != http.StatusRequestEntityTooLarge || env.Error == nil {
					t.Fatalf("PUT %s, session %s = %d %+v, want 413", path, sid, status, env.Error)
				}
				const want = "{Kind:too_large Message:lines too large to store: 1, named by number; the others are stored Problems:[1]}"
				if got := fmt.Sprintf("%+v", *env.Error); got != want {
					t.Errorf("PUT %s, session %s = %s, want %s", path, sid, got, want)
				}
				status, env = call(t, h, accountB, "PUT", path, batch(sid, small))
				if status != http.StatusOK {
					t.Errorf("PUT %s, session %s, small lines = %d %+v, want 200", path, sid, status, env.Error)
				}
			}
		}
	})
}

// handedOver runs handOver just before the git info is written, the moment
// between a check of the owner and the write.
type handedOver struct {
	session.Store
	handOver func()
}

func (s handedOver) SetGitInfoIfMissing(ctx context.Context, accountID, sessionID, origin, branch string) error {
	s.handOver()
	return s.Store.SetGitInfoIfMissing(ctx, accountID, sessionID, origin, branch)
}

func TestGitInfoIsNotWrittenToASessionThatChangedHands(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		h := Handler(handedOver{st, func() {
			ctx := context.Background()
			if _, err := st.DeleteSessions(ctx, session.ForgetQuery{AccountID: accountB, SessionIDs: []string{"s1"}}); err != nil {
				t.Error(err)
			}
			if err := st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: accountA, LastSeen: t0}); err != nil {
				t.Error(err)
			}
		}}, Options{Account: headerAccount})
		putSession(t, h, accountB, session.Session{SessionID: "s1", LastSeen: t0})
		mustOK(t, h, accountB, "POST", "/sessions/s1/git", map[string]any{"origin": "o-b", "branch": "b"}, nil)
		var got session.Doc
		mustOK(t, h, accountA, "GET", "/sessions/s1", nil, &got)
		if got["git_origin"] != nil || got["git_branch"] != nil {
			t.Errorf("another account's git info was written: %v", got)
		}
	})
}
