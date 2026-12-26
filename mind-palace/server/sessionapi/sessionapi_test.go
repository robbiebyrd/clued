package sessionapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const (
	accountA = "acc-a"
	accountB = "acc-b"
	// accountHeader selects the principal in tests; the real server resolves
	// it from the bearer token.
	accountHeader = "X-Test-Account"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Kind     string   `json:"kind"`
		Message  string   `json:"message"`
		Problems []string `json:"problems"`
	} `json:"error"`
}

func headerAccount(r *http.Request) (string, bool) {
	a := r.Header.Get(accountHeader)
	return a, a != ""
}

func newHandler(t *testing.T, opts Options) (http.Handler, session.Store) {
	t.Helper()
	if opts.Account == nil {
		opts.Account = headerAccount
	}
	st := memsession.New()
	return Handler(st, opts), st
}

// call sends one request. A string or []byte body is sent as is; anything
// else is JSON-encoded. An empty account sends no account header.
func call(t *testing.T, h http.Handler, account, method, path string, body any) (int, envelope) {
	t.Helper()
	var raw []byte
	switch b := body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	case []byte:
		raw = b
	default:
		var err error
		if raw, err = json.Marshal(b); err != nil {
			t.Fatalf("marshal body: %v", err)
		}
	}
	req := httptest.NewRequest(method, Prefix+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if account != "" {
		req.Header.Set(accountHeader, account)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("%s %s: response is not an envelope: %v\n%s", method, path, err, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("%s %s: Content-Type = %q", method, path, rec.Header().Get("Content-Type"))
	}
	return rec.Code, env
}

// mustOK sends a request that must succeed and decodes its result into out.
func mustOK(t *testing.T, h http.Handler, account, method, path string, body, out any) {
	t.Helper()
	status, env := call(t, h, account, method, path, body)
	if status != http.StatusOK || !env.OK {
		t.Fatalf("%s %s: status %d, envelope %+v", method, path, status, env.Error)
	}
	if out != nil {
		if err := json.Unmarshal(env.Result, out); err != nil {
			t.Fatalf("%s %s: decode result: %v\n%s", method, path, err, env.Result)
		}
	}
}

// mustFail sends a request that must fail with the given status and kind.
func mustFail(t *testing.T, h http.Handler, account, method, path string, body any, status int, kind string) {
	t.Helper()
	got, env := call(t, h, account, method, path, body)
	if got != status || env.OK || env.Error == nil || env.Error.Kind != kind {
		t.Fatalf("%s %s: status %d envelope ok=%v error=%+v, want %d %s", method, path, got, env.OK, env.Error, status, kind)
	}
}

func putSession(t *testing.T, h http.Handler, account string, s session.Session) {
	t.Helper()
	mustOK(t, h, account, "PUT", "/sessions", s, nil)
}

func docsOf(t *testing.T, h http.Handler, account, method, path string, body any) []session.Doc {
	t.Helper()
	var out []session.Doc
	mustOK(t, h, account, method, path, body, &out)
	return out
}

func TestUpsertAndGetSessionStampsAndScopesAccount(t *testing.T) {
	h, _ := newHandler(t, Options{})
	putSession(t, h, accountA, session.Session{SessionID: "s1", AccountID: "foreign", Cwd: "/w", LastSeen: t0})

	var got session.Doc
	mustOK(t, h, accountA, "GET", "/sessions/s1", nil, &got)
	if got["account_id"] != accountA {
		t.Errorf("account_id = %v, want the principal's %q", got["account_id"], accountA)
	}
	if got["cwd"] != "/w" || got["session_id"] != "s1" {
		t.Errorf("session = %v", got)
	}
	if got["started_at"] != t0.Format(time.RFC3339Nano) || got["last_seen"] != t0.Format(time.RFC3339Nano) {
		t.Errorf("times = %v / %v, want %s", got["started_at"], got["last_seen"], t0.Format(time.RFC3339Nano))
	}
	if _, has := got["_id"]; has {
		t.Errorf("_id leaked: %v", got)
	}

	mustFail(t, h, accountB, "GET", "/sessions/s1", nil, http.StatusNotFound, KindNotFound)
	mustFail(t, h, accountA, "GET", "/sessions/missing", nil, http.StatusNotFound, KindNotFound)
}

func TestTouchSession(t *testing.T) {
	h, _ := newHandler(t, Options{})
	putSession(t, h, accountA, session.Session{SessionID: "s1", LastSeen: t0})
	later := t0.Add(time.Hour)

	mustOK(t, h, accountB, "POST", "/sessions/s1/touch", map[string]any{"at": later}, nil)
	var got session.Doc
	mustOK(t, h, accountA, "GET", "/sessions/s1", nil, &got)
	if got["last_seen"] != t0.Format(time.RFC3339Nano) {
		t.Errorf("another account touched the session: last_seen = %v", got["last_seen"])
	}

	mustOK(t, h, accountA, "POST", "/sessions/s1/touch", map[string]any{"at": later}, nil)
	mustOK(t, h, accountA, "GET", "/sessions/s1", nil, &got)
	if got["last_seen"] != later.Format(time.RFC3339Nano) {
		t.Errorf("last_seen = %v, want %s", got["last_seen"], later.Format(time.RFC3339Nano))
	}

	mustFail(t, h, accountA, "POST", "/sessions/s1/touch", map[string]any{}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "POST", "/sessions/s1/touch", `{"at": "yesterday"}`, http.StatusBadRequest, KindInvalid)
}

func TestSetGitInfoIfMissing(t *testing.T) {
	h, _ := newHandler(t, Options{})
	putSession(t, h, accountA, session.Session{SessionID: "s1", LastSeen: t0})

	// Another account cannot fill it in, and a missing session is a no-op.
	mustOK(t, h, accountB, "POST", "/sessions/s1/git", map[string]any{"origin": "o-b", "branch": "b"}, nil)
	mustOK(t, h, accountA, "POST", "/sessions/absent/git", map[string]any{"origin": "o", "branch": "b"}, nil)
	var got session.Doc
	mustOK(t, h, accountA, "GET", "/sessions/s1", nil, &got)
	if _, has := got["git_origin"]; has {
		t.Errorf("another account wrote git info: %v", got)
	}
	mustFail(t, h, accountA, "GET", "/sessions/absent", nil, http.StatusNotFound, KindNotFound)

	mustOK(t, h, accountA, "POST", "/sessions/s1/git", map[string]any{"origin": "o-1", "branch": "main"}, nil)
	mustOK(t, h, accountA, "POST", "/sessions/s1/git", map[string]any{"origin": "o-2", "branch": "other"}, nil)
	mustOK(t, h, accountA, "GET", "/sessions/s1", nil, &got)
	if got["git_origin"] != "o-1" || got["git_branch"] != "main" {
		t.Errorf("git info = %v / %v, want o-1 / main", got["git_origin"], got["git_branch"])
	}

	mustFail(t, h, accountA, "POST", "/sessions/s1/git", map[string]any{"branch": "x"}, http.StatusBadRequest, KindInvalid)
}

func TestFindSessions(t *testing.T) {
	h, _ := newHandler(t, Options{})
	putSession(t, h, accountA, session.Session{SessionID: "s1", ProjectPath: "/p/one", LastSeen: t0})
	putSession(t, h, accountA, session.Session{SessionID: "s2", ProjectPath: "/p/two", LastSeen: t0.Add(time.Minute)})
	putSession(t, h, accountB, session.Session{SessionID: "s3", ProjectPath: "/p/one", LastSeen: t0})

	// AccountID in the body is ignored in favour of the principal's.
	found := docsOf(t, h, accountA, "POST", "/sessions/find", session.SessionQuery{AccountID: accountB})
	if len(found) != 2 || found[0]["session_id"] != "s2" || found[1]["session_id"] != "s1" {
		t.Fatalf("find = %v, want s2 then s1", found)
	}
	for _, d := range found {
		if _, has := d["account_id"]; has {
			t.Errorf("projection leaked account_id: %v", d)
		}
	}
	found = docsOf(t, h, accountA, "POST", "/sessions/find", session.SessionQuery{ProjectPathRe: "ONE$"})
	if len(found) != 1 || found[0]["session_id"] != "s1" {
		t.Errorf("find by regex = %v, want s1", found)
	}
	if found := docsOf(t, h, "nobody-else", "POST", "/sessions/find", session.SessionQuery{}); len(found) != 0 {
		t.Errorf("foreign account sees %v", found)
	}
	mustFail(t, h, accountA, "POST", "/sessions/find", session.SessionQuery{QueryRe: "("}, http.StatusBadRequest, KindInvalid)
}

func bashEvent(sid, cmd string, at time.Time) session.Doc {
	return session.Doc{"session_id": sid, "account_id": "foreign", "tool_name": "Bash", "tool_input": map[string]any{"command": cmd}, "created_at": at.Format(time.RFC3339Nano),
		"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Bash", "kind": "shell", "command": cmd}}}
}

func TestHookEventsAndBashEvents(t *testing.T) {
	h, st := newHandler(t, Options{})
	var ack map[string]int
	mustOK(t, h, accountA, "POST", "/hook-events", []session.Doc{
		bashEvent("s1", "git status", t0),
		bashEvent("s1", "go test", t0.Add(time.Minute)),
		{"session_id": "s1", "tool_name": "Read", "tool_use_id": "tu-1"},
	}, &ack)
	if ack["inserted"] != 3 {
		t.Errorf("inserted = %d, want 3", ack["inserted"])
	}

	stored, err := st.Unenriched(context.Background(), "hook_events", "probe", 10)
	if err != nil || len(stored) != 3 {
		t.Fatalf("stored = %v, %v", stored, err)
	}
	for _, d := range stored {
		if d["account_id"] != accountA {
			t.Errorf("account_id = %v, want %q", d["account_id"], accountA)
		}
	}
	if at, isTime := stored[1]["created_at"].(time.Time); !isTime || !at.Equal(t0.Add(time.Minute)) {
		t.Errorf("created_at = %#v, want the parsed time", stored[1]["created_at"])
	}

	// BashEvents: newest first, projected, scoped.
	var found []session.CommandRow
	mustOK(t, h, accountA, "POST", "/bash-events", session.CommandQuery{AccountID: accountB, PatternRe: "^g"}, &found)
	if len(found) != 2 || found[0].Command != "go test" || found[1].Command != "git status" || found[0].Agent != "claude-code" || found[0].SessionID != "s1" {
		t.Fatalf("bash events = %+v", found)
	}
	if !found[0].CreatedAt.Equal(t0.Add(time.Minute)) {
		t.Errorf("created_at = %v", found[0].CreatedAt)
	}
	mustOK(t, h, accountB, "POST", "/bash-events", session.CommandQuery{}, &found)
	if len(found) != 0 {
		t.Errorf("account B sees %v", found)
	}
	mustOK(t, h, accountA, "POST", "/bash-events", session.CommandQuery{SessionIDs: []string{"other"}}, &found)
	if len(found) != 0 {
		t.Errorf("session filter ignored: %v", found)
	}
	mustFail(t, h, accountA, "POST", "/bash-events", session.CommandQuery{PatternRe: "("}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "POST", "/bash-events", session.CommandQuery{SessionIDs: []string{"../x"}}, http.StatusBadRequest, KindInvalid)

	// Bad batches: not an array, an element without a session id, an unsafe id.
	mustFail(t, h, accountA, "POST", "/hook-events", session.Doc{"session_id": "s1"}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "POST", "/hook-events", []session.Doc{{"tool_name": "Bash"}}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "POST", "/hook-events", []session.Doc{{"session_id": "a/b"}}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "POST", "/hook-events", `[null]`, http.StatusBadRequest, KindInvalid)
	if stored, _ := st.Unenriched(context.Background(), "hook_events", "probe", 10); len(stored) != 3 {
		t.Errorf("a rejected batch was stored: %d events", len(stored))
	}
}

// toolEvent is a hook event whose agent_event carries the tool call id.
func toolEvent(sid, callID string) session.Doc {
	return session.Doc{"session_id": sid, "agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Read", "call_id": callID}}}
}

func TestHookEventIDsByToolUse(t *testing.T) {
	h, _ := newHandler(t, Options{})
	mustOK(t, h, accountA, "POST", "/hook-events", []session.Doc{
		toolEvent("s1", "tu-1"),
		toolEvent("s1", "tu-2"),
		toolEvent("s2", "tu-1"),
	}, nil)
	var ids []string
	mustOK(t, h, accountA, "POST", "/hook-events/by-tool-use", map[string]any{"session_id": "s1", "tool_use_ids": []string{"tu-1", "tu-3"}}, &ids)
	if len(ids) != 1 {
		t.Errorf("ids = %v, want one", ids)
	}
	mustOK(t, h, accountA, "POST", "/hook-events/by-tool-use", map[string]any{"tool_use_ids": []string{"tu-1"}}, &ids)
	if len(ids) != 2 {
		t.Errorf("ids across sessions = %v, want two", ids)
	}
	mustOK(t, h, accountA, "POST", "/hook-events/by-tool-use", map[string]any{"session_id": "s1", "tool_use_ids": []string{"none"}}, &ids)
	if ids == nil || len(ids) != 0 {
		t.Errorf("no match = %#v, want an empty list", ids)
	}
	// The token's account scopes the lookup, whatever account the body names.
	for _, body := range []map[string]any{
		{"session_id": "s1", "tool_use_ids": []string{"tu-1", "tu-2"}},
		{"tool_use_ids": []string{"tu-1", "tu-2"}},
		{"account_id": accountA, "accountID": accountA, "session_id": "s1", "tool_use_ids": []string{"tu-1"}},
	} {
		mustOK(t, h, accountB, "POST", "/hook-events/by-tool-use", body, &ids)
		if ids == nil || len(ids) != 0 {
			t.Errorf("another account's lookup %v = %#v, want an empty list", body, ids)
		}
	}
	mustFail(t, h, accountA, "POST", "/hook-events/by-tool-use", map[string]any{"session_id": "a/b"}, http.StatusBadRequest, KindInvalid)
}

// insertSpy keeps the hook events the handler passes to the store.
type insertSpy struct {
	session.Store
	events []session.Doc
}

func (s *insertSpy) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	s.events = append(s.events, ev)
	return s.Store.InsertHookEvent(ctx, ev)
}

// TestHookEventsDropTheCallersID: a string _id spelling another event's
// ObjectID would make the enrichment loop, which writes by _id, enrich that
// event, whichever account has it.
func TestHookEventsDropTheCallersID(t *testing.T) {
	spy := &insertSpy{Store: memsession.New()}
	h := Handler(spy, Options{Account: func(*http.Request) (string, bool) { return accountB, true }})
	mustOK(t, h, accountB, "POST", "/hook-events", []session.Doc{{"_id": "6b2b77f27fc99e5bbcf99a33", "session_id": "s1", "hook_event_name": "Stop"}}, nil)
	if len(spy.events) != 1 || spy.events[0]["hook_event_name"] != "Stop" {
		t.Fatalf("stored %v, want the event", spy.events)
	}
	if id, ok := spy.events[0]["_id"]; ok {
		t.Errorf("the caller's _id %v reached the store", id)
	}
}

func TestLastModelBefore(t *testing.T) {
	h, _ := newHandler(t, Options{})
	assistant := func(sid string, seq int, model string) session.TranscriptLine {
		return session.TranscriptLine{SessionID: sid, Seq: seq, Line: map[string]any{"type": "assistant", "message": map[string]any{"model": model}}}
	}
	mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{assistant("s1", 0, "claude-a"), assistant("s1", 1, "claude-b")}, nil)
	for _, c := range []struct {
		name, account string
		body          map[string]any
		want          string
	}{
		{"newest", accountA, map[string]any{"session_id": "s1"}, "claude-b"},
		{"below a seq", accountA, map[string]any{"session_id": "s1", "seq": 1}, "claude-a"},
		{"another account's session", accountB, map[string]any{"session_id": "s1"}, ""},
		{"an account named in the body is ignored", accountB, map[string]any{"account_id": accountA, "accountID": accountA, "session_id": "s1"}, ""},
	} {
		model := "unset"
		mustOK(t, h, c.account, "POST", "/transcript-lines/last-model", c.body, &model)
		if model != c.want {
			t.Errorf("%s: model = %q, want %q", c.name, model, c.want)
		}
	}
	mustFail(t, h, accountA, "POST", "/transcript-lines/last-model", map[string]any{"session_id": "a/b"}, http.StatusBadRequest, KindInvalid)
}

func line(sid string, seq int) session.TranscriptLine {
	return session.TranscriptLine{SessionID: sid, Seq: seq, Line: map[string]any{"type": "human", "seq": seq}, AccountID: "foreign"}
}

func TestTranscriptLines(t *testing.T) {
	h, _ := newHandler(t, Options{})
	var ack map[string]int
	mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{line("s1", 1), line("s1", 0)}, &ack)
	if ack["upserted"] != 2 {
		t.Errorf("upserted = %d, want 2", ack["upserted"])
	}

	var n int
	mustOK(t, h, accountA, "GET", "/transcript-lines/count?session=s1", nil, &n)
	if n != 2 {
		t.Errorf("count = %d, want 2", n)
	}
	mustOK(t, h, accountB, "GET", "/transcript-lines/count?session=s1", nil, &n)
	if n != 0 {
		t.Errorf("count for another account = %d, want 0", n)
	}
	mustFail(t, h, accountA, "GET", "/transcript-lines/count", nil, http.StatusBadRequest, KindInvalid)

	got := docsOf(t, h, accountA, "POST", "/transcript-lines/query", session.LineQuery{AccountID: accountB, SessionID: "s1"})
	if len(got) != 2 || got[0]["seq"] != float64(0) || got[1]["seq"] != float64(1) {
		t.Fatalf("lines = %v, want seq 0 then 1", got)
	}
	if got[0]["account_id"] != accountA || got[0].Line()["type"] != "human" {
		t.Errorf("line = %v", got[0])
	}
	got = docsOf(t, h, accountA, "POST", "/transcript-lines/query", session.LineQuery{SessionID: "s1", Descending: true, Limit: 1})
	if len(got) != 1 || got[0]["seq"] != float64(1) {
		t.Errorf("descending limit 1 = %v", got)
	}
	if got := docsOf(t, h, accountB, "POST", "/transcript-lines/query", session.LineQuery{SessionID: "s1"}); len(got) != 0 {
		t.Errorf("account B sees %v", got)
	}
	mustFail(t, h, accountA, "POST", "/transcript-lines/query", session.LineQuery{}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{{Seq: 1}}, http.StatusBadRequest, KindInvalid)
}

func TestTranscriptBatchCap(t *testing.T) {
	h, _ := newHandler(t, Options{MaxLines: 3})
	batch := func(n int) []session.TranscriptLine {
		out := make([]session.TranscriptLine, n)
		for i := range out {
			out[i] = line("s1", i)
		}
		return out
	}
	mustOK(t, h, accountA, "PUT", "/transcript-lines", batch(3), nil)
	mustFail(t, h, accountA, "PUT", "/transcript-lines", batch(4), http.StatusBadRequest, KindInvalid)
	var n int
	mustOK(t, h, accountA, "GET", "/transcript-lines/count?session=s1", nil, &n)
	if n != 3 {
		t.Errorf("count = %d, want 3 (the rejected batch must not be stored)", n)
	}

	// The default cap is 500.
	h, _ = newHandler(t, Options{})
	mustOK(t, h, accountA, "PUT", "/transcript-lines", batch(DefaultMaxLines), nil)
	mustFail(t, h, accountA, "PUT", "/transcript-lines", batch(DefaultMaxLines+1), http.StatusBadRequest, KindInvalid)
}

func TestSubagentLines(t *testing.T) {
	h, _ := newHandler(t, Options{})
	mustOK(t, h, accountA, "PUT", "/subagent-lines", session.SubagentLine{SessionID: "s1", SubagentID: "b", Seq: 0, Line: map[string]any{"t": "x"}, AccountID: "foreign"}, nil)
	var ack map[string]int
	mustOK(t, h, accountA, "PUT", "/subagent-lines", []session.SubagentLine{
		{SessionID: "s1", SubagentID: "a", Seq: 1, Line: map[string]any{"t": "y"}},
		{SessionID: "s1", SubagentID: "a", Seq: 0, Line: map[string]any{"t": "z"}},
	}, &ack)
	if ack["upserted"] != 2 {
		t.Errorf("upserted = %d, want 2", ack["upserted"])
	}

	var ids []string
	mustOK(t, h, accountA, "GET", "/subagents?session=s1", nil, &ids)
	if strings.Join(ids, ",") != "a,b" {
		t.Errorf("subagent ids = %v, want a,b", ids)
	}
	mustOK(t, h, accountB, "GET", "/subagents?session=s1", nil, &ids)
	if ids == nil || len(ids) != 0 {
		t.Errorf("account B sees %#v", ids)
	}

	got := docsOf(t, h, accountA, "POST", "/subagent-lines/query", map[string]any{"session_id": "s1", "subagent_id": "a"})
	if len(got) != 2 || got[0]["seq"] != float64(0) || got[1]["seq"] != float64(1) || got[0]["account_id"] != accountA {
		t.Errorf("subagent lines = %v", got)
	}
	if got := docsOf(t, h, accountB, "POST", "/subagent-lines/query", map[string]any{"session_id": "s1", "subagent_id": "a"}); len(got) != 0 {
		t.Errorf("account B sees %v", got)
	}
	mustFail(t, h, accountA, "POST", "/subagent-lines/query", map[string]any{"session_id": "s1"}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "PUT", "/subagent-lines", session.SubagentLine{SessionID: "s1", SubagentID: "../a"}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "PUT", "/subagent-lines", `[{"session_id": "s1", "subagent_id": "a", "seq": "x"}]`, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "PUT", "/subagent-lines", `42`, http.StatusBadRequest, KindInvalid)
}

// A line of another agent does not always name the folder it was written
// in, and an excluded folder can be honoured only when it is known.
func TestCodexLineNeedsItsFolder(t *testing.T) {
	h, st := newHandler(t, Options{})
	stored := func(collection string) int {
		t.Helper()
		found, err := st.Unenriched(context.Background(), collection, "none", 0)
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	for _, c := range []struct {
		path, collection string
		body             func(agent, cwd string) any
	}{
		{"/transcript-lines", "transcript_lines", func(agent, cwd string) any {
			l := line("s1", 1)
			l.Agent, l.Cwd = agent, cwd
			return []session.TranscriptLine{line("s1", 0), l}
		}},
		{"/subagent-lines", "subagent_lines", func(agent, cwd string) any {
			lines := subBatch(2)
			lines[1].Agent, lines[1].Cwd = agent, cwd
			return lines
		}},
	} {
		for _, none := range []string{"", " "} {
			status, env := call(t, h, accountA, "PUT", c.path, c.body("codex", none))
			if status != http.StatusBadRequest || env.Error == nil || env.Error.Kind != KindInvalid ||
				!strings.Contains(env.Error.Message, "line 1") || !strings.Contains(env.Error.Message, "cwd") {
				t.Errorf("PUT %s with cwd %q = %d %+v, want 400 invalid naming the line and cwd", c.path, none, status, env.Error)
			}
			if n := stored(c.collection); n != 0 {
				t.Errorf("PUT %s with cwd %q stored %d lines", c.path, none, n)
			}
		}
		for _, agent := range []string{"", "claude-code"} {
			mustOK(t, h, accountA, "PUT", c.path, c.body(agent, ""), nil)
		}
		var ack struct{ Upserted int }
		mustOK(t, h, accountA, "PUT", c.path, c.body("codex", "/work/shop"), &ack)
		if n := stored(c.collection); n != 2 || ack.Upserted != 2 {
			t.Errorf("PUT %s with cwd: %d stored, %d acknowledged; want 2", c.path, n, ack.Upserted)
		}
	}
	mustFail(t, h, accountA, "PUT", "/subagent-lines", session.SubagentLine{SessionID: "s1", SubagentID: "b", Agent: "codex"}, http.StatusBadRequest, KindInvalid)
}

// A client may name Claude Code; its documents never do, whoever sent them.
func TestAClaudeCodeLineIsStoredWithoutItsName(t *testing.T) {
	st := memsession.New()
	h := Handler(linestore.Wrap(st), Options{Account: headerAccount})
	l, subs := line("s1", 0), subBatch(1)
	l.Agent, subs[0].Agent = "claude-code", "claude-code"
	mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{l}, nil)
	mustOK(t, h, accountA, "PUT", "/subagent-lines", subs, nil)
	for _, collection := range []string{"transcript_lines", "subagent_lines"} {
		found, err := st.Unenriched(context.Background(), collection, "none", 0)
		if err != nil || len(found) != 1 {
			t.Fatalf("%s: %d stored, %v; want 1", collection, len(found), err)
		}
		if agent, has := found[0]["agent"]; has {
			t.Errorf("%s: stored with agent %v", collection, agent)
		}
	}
}

// The route names the lines the store refuses, stores the others, and keeps
// answering 502 for every other failure of the store.
func TestRefusedLineOnTheRoute(t *testing.T) {
	big := map[string]any{"text": strings.Repeat("x", 5000)}
	for _, path := range []string{"/transcript-lines", "/subagent-lines"} {
		st := memsession.New()
		h := Handler(linestore.Wrap(sessiontest.WithLineLimit(st, 4096)), Options{Account: headerAccount, TranscriptLines: true})
		lines := subBatch(5) // a transcript line has all of its fields but subagent_id
		lines[1].Line, lines[3].Line = big, big
		for range 2 {
			status, env := call(t, h, accountA, "PUT", path, lines)
			if status != http.StatusRequestEntityTooLarge || env.OK || env.Error == nil || env.Error.Kind != KindTooLarge || !slices.Equal(env.Error.Problems, []string{"1", "3"}) {
				t.Fatalf("PUT %s = %d %+v, want 413 too_large naming 1 and 3", path, status, env.Error)
			}
		}
		query, body := "/transcript-lines/query", map[string]any{"sessionId": "s1"}
		if path == "/subagent-lines" {
			query, body = "/subagent-lines/query", map[string]any{"session_id": "s1", "subagent_id": lines[0].SubagentID}
		}
		var stored []any
		for _, d := range docsOf(t, h, accountA, "POST", query, body) {
			stored = append(stored, d["seq"])
		}
		if fmt.Sprint(stored) != "[0 2 4]" {
			t.Errorf("PUT %s stored the lines %v, want 0, 2 and 4", path, stored)
		}
		if path == "/subagent-lines" {
			status, env := call(t, h, accountA, "PUT", path, lines[3]) // alone, as older clients send it
			if status != http.StatusRequestEntityTooLarge || env.Error == nil || !slices.Equal(env.Error.Problems, []string{"3"}) {
				t.Errorf("PUT %s of one line = %d %+v, want 413 naming 3", path, status, env.Error)
			}
		}

		for name, failure := range map[string]error{
			"another failure":          errors.New("store down"),
			"a refusal without a name": fmt.Errorf("%w: the document", session.ErrTooLarge),
		} {
			h := Handler(failingLines{memsession.New(), failure}, Options{Account: headerAccount})
			if status, env := call(t, h, accountA, "PUT", path, lines); status != http.StatusBadGateway || env.Error == nil || env.Error.Kind != KindStore || len(env.Error.Problems) != 0 {
				t.Errorf("PUT %s, %s = %d %+v, want 502 store", path, name, status, env.Error)
			}
		}
	}
}

// The route names the events that no document can hold by their place in the
// request, stores the others, and answers 502 for every other failure.
func TestRefusedEventOnTheRoute(t *testing.T) {
	st := memsession.New()
	h := Handler(refusingEvents{st}, Options{Account: headerAccount})
	event := func(sid string) session.Doc { return session.Doc{"session_id": sid, "hook_event_name": "Stop"} }
	status, env := call(t, h, accountA, "POST", "/hook-events", []session.Doc{event("never"), event("s1"), event("never"), event("s2")})
	if status != http.StatusRequestEntityTooLarge || env.OK || env.Error == nil || env.Error.Kind != KindTooLarge || !slices.Equal(env.Error.Problems, []string{"0", "2"}) || strings.Contains(env.Error.Message, "secret") {
		t.Errorf("POST /hook-events = %d %+v, want 413 too_large naming 0 and 2", status, env.Error)
	}
	evs, err := st.Unenriched(context.Background(), "hook_events", "none", 0)
	if err != nil || len(evs) != 2 {
		t.Errorf("%d events are stored, %v; want the other 2", len(evs), err)
	}
	status, env = call(t, h, accountA, "POST", "/hook-events", []session.Doc{event("never"), event("down")})
	if status != http.StatusBadGateway || env.Error == nil || env.Error.Kind != KindStore || len(env.Error.Problems) != 0 {
		t.Errorf("a store that is down = %d %+v, want 502 store", status, env.Error)
	}
}

// refusingEvents can hold no event of the session never, and is down for down.
type refusingEvents struct{ session.Store }

func (s refusingEvents) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	switch ev["session_id"] {
	case "never":
		return fmt.Errorf("%w: the key secret", session.ErrTooLarge)
	case "down":
		return errors.New("store down")
	}
	return s.Store.InsertHookEvent(ctx, ev)
}

// failingLines fails every write of lines.
type failingLines struct {
	session.Store
	err error
}

func (s failingLines) UpsertTranscriptLines(context.Context, []session.TranscriptLine) error {
	return s.err
}

func (s failingLines) UpsertSubagentLines(context.Context, []session.SubagentLine) error {
	return s.err
}

// subagentCalls counts the store calls behind PUT /subagent-lines and can
// fail the batch ones.
type subagentCalls struct {
	session.Store
	mu          sync.Mutex
	single      int
	batches     []int
	failBatches error
}

func (s *subagentCalls) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	s.mu.Lock()
	s.single++
	s.mu.Unlock()
	return s.Store.UpsertSubagentLine(ctx, l)
}

func (s *subagentCalls) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	s.mu.Lock()
	s.batches = append(s.batches, len(lines))
	fail := s.failBatches
	s.mu.Unlock()
	if fail != nil {
		return fail
	}
	return s.Store.UpsertSubagentLines(ctx, lines)
}

func subBatch(n int) []session.SubagentLine {
	out := make([]session.SubagentLine, n)
	for i := range out {
		out[i] = session.SubagentLine{SessionID: "s1", SubagentID: "a", Seq: i, Line: map[string]any{"t": "x"}}
	}
	return out
}

func TestSubagentBatchIsOneStoreCallAndCapped(t *testing.T) {
	spy := &subagentCalls{Store: memsession.New()}
	h := Handler(spy, Options{Account: headerAccount, MaxLines: 3})
	var ack map[string]int
	mustOK(t, h, accountA, "PUT", "/subagent-lines", subBatch(3), &ack)
	if ack["upserted"] != 3 {
		t.Errorf("upserted = %d, want 3", ack["upserted"])
	}
	// The cap and its refusal are PUT /transcript-lines'.
	mustFail(t, h, accountA, "PUT", "/subagent-lines", subBatch(4), http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "PUT", "/transcript-lines", make([]session.TranscriptLine, 4), http.StatusBadRequest, KindInvalid)
	// The single-object body older clients send still works.
	mustOK(t, h, accountA, "PUT", "/subagent-lines", session.SubagentLine{SessionID: "s1", SubagentID: "b", Seq: 0, Line: map[string]any{}}, &ack)
	if ack["upserted"] != 1 {
		t.Errorf("upserted = %d, want 1", ack["upserted"])
	}
	spy.mu.Lock()
	batches, single := append([]int(nil), spy.batches...), spy.single
	spy.mu.Unlock()
	if !reflect.DeepEqual(batches, []int{3, 1}) || single != 0 {
		t.Errorf("store calls: batches %v, single %d; want one batch call per request", batches, single)
	}
	if got := docsOf(t, h, accountA, "POST", "/subagent-lines/query", map[string]any{"session_id": "s1", "subagent_id": "a"}); len(got) != 3 {
		t.Errorf("stored %d lines, want 3 (the refused batch must not be stored)", len(got))
	}

	// The default cap is 500.
	h = Handler(spy, Options{Account: headerAccount})
	mustOK(t, h, accountA, "PUT", "/subagent-lines", subBatch(DefaultMaxLines), nil)
	mustFail(t, h, accountA, "PUT", "/subagent-lines", subBatch(DefaultMaxLines+1), http.StatusBadRequest, KindInvalid)

	// A failed bulk write cannot say how many lines it stored.
	spy.failBatches = errors.New("connection reset")
	status, env := call(t, h, accountA, "PUT", "/subagent-lines", subBatch(2))
	if status != http.StatusBadGateway || env.Error == nil || env.Error.Kind != KindStore ||
		!strings.Contains(env.Error.Message, "connection reset") || !strings.Contains(env.Error.Message, "of 2 subagent lines") {
		t.Errorf("status %d, error %+v", status, env.Error)
	}
}

func TestBlobs(t *testing.T) {
	h, _ := newHandler(t, Options{})
	blob := session.Blob{SessionID: "s1", BlobType: "tool-result", Name: "r1.txt", Content: "hello", Encoding: "utf8", AccountID: "foreign"}
	mustOK(t, h, accountA, "PUT", "/blobs", blob, nil)
	blob.Content = "hello again"
	mustOK(t, h, accountA, "PUT", "/blobs", blob, nil)

	got := docsOf(t, h, accountA, "POST", "/blobs/query", map[string]any{"session_id": "s1"})
	if len(got) != 1 || got[0]["content"] != "hello again" || got[0]["account_id"] != accountA || got[0]["name"] != "r1.txt" {
		t.Errorf("blobs = %v", got)
	}
	if got := docsOf(t, h, accountB, "POST", "/blobs/query", map[string]any{"session_id": "s1"}); len(got) != 0 {
		t.Errorf("account B sees %v", got)
	}
	mustFail(t, h, accountA, "PUT", "/blobs", session.Blob{SessionID: "s1", BlobType: "tool-result", Name: "../etc/passwd"}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "PUT", "/blobs", session.Blob{SessionID: "s1", Name: "x"}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "POST", "/blobs/query", map[string]any{}, http.StatusBadRequest, KindInvalid)
}

// blobCalls records which blob read each request made.
type blobCalls struct {
	session.Store
	mu    sync.Mutex
	calls []string
}

func (b *blobCalls) Blobs(ctx context.Context, account, sessionID string) ([]session.Doc, error) {
	b.mu.Lock()
	b.calls = append(b.calls, "all")
	b.mu.Unlock()
	return b.Store.Blobs(ctx, account, sessionID)
}

func (b *blobCalls) BlobsOfType(ctx context.Context, account, sessionID, blobType string) ([]session.Doc, error) {
	b.mu.Lock()
	b.calls = append(b.calls, blobType)
	b.mu.Unlock()
	return b.Store.BlobsOfType(ctx, account, sessionID, blobType)
}

func TestBlobsOfType(t *testing.T) {
	spy := &blobCalls{Store: memsession.New()}
	h := Handler(spy, Options{Account: headerAccount})
	for _, b := range []session.Blob{
		{SessionID: "s1", BlobType: "subagent-meta", Name: "agent-b.meta.json", Content: "{}", Encoding: "utf8"},
		{SessionID: "s1", BlobType: "subagent-meta", Name: "agent-a.meta.json", Content: "{}", Encoding: "utf8"},
		{SessionID: "s1", BlobType: "file-history", Name: "h@v1", Content: "aGk=", Encoding: "base64"},
	} {
		mustOK(t, h, accountA, "PUT", "/blobs", b, nil)
	}
	names := func(docs []session.Doc) []string {
		out := []string{}
		for _, d := range docs {
			out = append(out, fmt.Sprint(d["name"]))
		}
		return out
	}
	got := docsOf(t, h, accountA, "POST", "/blobs/query", map[string]any{"session_id": "s1", "blob_type": "subagent-meta"})
	if !reflect.DeepEqual(names(got), []string{"agent-a.meta.json", "agent-b.meta.json"}) {
		t.Errorf("subagent-meta blobs = %v", names(got))
	}
	if got := docsOf(t, h, accountA, "POST", "/blobs/query", map[string]any{"session_id": "s1"}); len(got) != 3 {
		t.Errorf("without blob_type: %d blobs, want every one", len(got))
	}
	if got := docsOf(t, h, accountA, "POST", "/blobs/query", map[string]any{"session_id": "s1", "blob_type": ""}); len(got) != 3 {
		t.Errorf("an empty blob_type: %d blobs, want every one", len(got))
	}
	if got := docsOf(t, h, accountA, "POST", "/blobs/query", map[string]any{"session_id": "s1", "blob_type": "no-such-type"}); len(got) != 0 {
		t.Errorf("an unknown type: %v", got)
	}
	if got := docsOf(t, h, accountB, "POST", "/blobs/query", map[string]any{"session_id": "s1", "blob_type": "subagent-meta"}); len(got) != 0 {
		t.Errorf("account B sees %v", got)
	}
	mustFail(t, h, accountA, "POST", "/blobs/query", map[string]any{"session_id": "s1", "blob_type": "../x"}, http.StatusBadRequest, KindInvalid)
	spy.mu.Lock()
	calls := append([]string(nil), spy.calls...)
	spy.mu.Unlock()
	if want := []string{"subagent-meta", "all", "all", "no-such-type", "subagent-meta"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("store reads %v, want %v", calls, want)
	}
}

func TestFullSession(t *testing.T) {
	h, _ := newHandler(t, Options{})
	putSession(t, h, accountA, session.Session{SessionID: "s1", LastSeen: t0})
	mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{line("s1", 0)}, nil)
	mustOK(t, h, accountA, "POST", "/hook-events", []session.Doc{{"session_id": "s1", "hook_event_name": "Stop"}}, nil)
	mustOK(t, h, accountA, "PUT", "/blobs", session.Blob{SessionID: "s1", BlobType: "tool-result", Name: "r", Content: "c", Encoding: "utf8"}, nil)

	var full session.Doc
	mustOK(t, h, accountA, "GET", "/sessions/s1/full", nil, &full)
	if full["session_id"] != "s1" || full["account_id"] != accountA {
		t.Errorf("full = %v", full)
	}
	for _, key := range []string{"transcript_lines", "subagent_lines", "blobs", "hook_events"} {
		list, isList := full[key].([]any)
		if !isList {
			t.Errorf("%s = %#v, want a list", key, full[key])
			continue
		}
		want := 1
		if key == "subagent_lines" {
			want = 0
		}
		if len(list) != want {
			t.Errorf("%s has %d entries, want %d", key, len(list), want)
		}
	}
	mustFail(t, h, accountB, "GET", "/sessions/s1/full", nil, http.StatusNotFound, KindNotFound)
	mustFail(t, h, accountA, "GET", "/sessions/none/full", nil, http.StatusNotFound, KindNotFound)
}

func TestFullSessionLists(t *testing.T) {
	h, _ := newHandler(t, Options{})
	putSession(t, h, accountA, session.Session{SessionID: "s1", LastSeen: t0})
	var full session.Doc
	mustOK(t, h, accountA, "GET", "/sessions/s1/full?lists=blobs,hook_events", nil, &full)
	for list, want := range map[string]bool{"transcript_lines": false, "subagent_lines": false, "blobs": true, "hook_events": true} {
		if _, has := full[list]; has != want {
			t.Errorf("%s is there: %v, want %v", list, has, want)
		}
	}
	mustFail(t, h, accountA, "GET", "/sessions/s1/full?lists=blobs,lines", nil, http.StatusBadRequest, KindInvalid)
}

func TestHookEventPages(t *testing.T) {
	h, _ := newHandler(t, Options{})
	for _, account := range []string{accountA, accountB} {
		var events []session.Doc
		for i := range 3 {
			events = append(events, session.Doc{"session_id": "s1", "hook_event_name": account, "n": i, "created_at": t0.Add(time.Duration(i) * time.Second)})
		}
		mustOK(t, h, account, "POST", "/hook-events", events, nil)
	}
	var got []any
	q := map[string]any{"sessionId": "s1", "limit": 2, "accountId": accountB, "AccountID": accountB}
	for {
		var page session.HookEventPage
		mustOK(t, h, accountA, "POST", "/hook-events/query", q, &page)
		for _, ev := range page.Events {
			if ev["hook_event_name"] != accountA || ev["_id"] != nil || ev["account_id"] != nil {
				t.Errorf("event %v", ev)
			}
			got = append(got, ev["n"])
		}
		if page.Next == "" {
			break
		}
		q["after"] = page.Next
	}
	if !reflect.DeepEqual(got, []any{0.0, 1.0, 2.0}) {
		t.Errorf("events %v", got)
	}
	var none map[string]any
	mustOK(t, h, accountA, "POST", "/hook-events/query", map[string]any{"sessionId": "none"}, &none)
	if !reflect.DeepEqual(none, map[string]any{"events": []any{}}) {
		t.Errorf("an unknown session: %v", none)
	}
	mustFail(t, h, accountA, "POST", "/hook-events/query", map[string]any{"sessionId": "../x"}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "POST", "/hook-events/query", map[string]any{"sessionId": "s1", "after": "x"}, http.StatusBadRequest, KindInvalid)
}

func TestBodyTooLarge(t *testing.T) {
	h, _ := newHandler(t, Options{MaxBody: 1024})
	big := session.Session{SessionID: "s1", Cwd: strings.Repeat("x", 2048), LastSeen: t0}
	mustFail(t, h, accountA, "PUT", "/sessions", big, http.StatusRequestEntityTooLarge, KindTooLarge)
	mustFail(t, h, accountA, "GET", "/sessions/s1", nil, http.StatusNotFound, KindNotFound)

	small := session.Session{SessionID: "s1", Cwd: "/w", LastSeen: t0}
	mustOK(t, h, accountA, "PUT", "/sessions", small, nil)

	// The default limit is 16 MiB: a blob just under it is accepted, one over it is not.
	h, _ = newHandler(t, Options{})
	blob := session.Blob{SessionID: "s1", BlobType: "file-history", Name: "f", Encoding: "utf8", Content: strings.Repeat("y", int(DefaultMaxBody)-256)}
	mustOK(t, h, accountA, "PUT", "/blobs", blob, nil)
	blob.Content = strings.Repeat("y", int(DefaultMaxBody)+1)
	mustFail(t, h, accountA, "PUT", "/blobs", blob, http.StatusRequestEntityTooLarge, KindTooLarge)
}

func TestMalformedJSON(t *testing.T) {
	h, _ := newHandler(t, Options{})
	for _, c := range []struct{ method, path string }{
		{"PUT", "/sessions"}, {"POST", "/sessions/s1/touch"}, {"POST", "/sessions/s1/git"}, {"POST", "/sessions/find"},
		{"POST", "/hook-events"}, {"POST", "/hook-events/by-tool-use"}, {"PUT", "/transcript-lines"},
		{"POST", "/transcript-lines/query"}, {"PUT", "/subagent-lines"}, {"POST", "/subagent-lines/query"},
		{"PUT", "/blobs"}, {"POST", "/blobs/query"}, {"POST", "/bash-events"},
	} {
		mustFail(t, h, accountA, c.method, c.path, `{"session_id": `, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, c.method, c.path, ``, http.StatusBadRequest, KindInvalid)
	}
	// The wrong JSON type for a typed field is also invalid.
	mustFail(t, h, accountA, "PUT", "/sessions", `{"session_id": 7}`, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "PUT", "/sessions", `[]`, http.StatusBadRequest, KindInvalid)
}

func TestUnsafeIDs(t *testing.T) {
	h, _ := newHandler(t, Options{})
	for _, id := range []string{"a%2Fb", "..", "%2E%2E%2Fx", "a%5Cb", "."} {
		mustFail(t, h, accountA, "GET", "/sessions/"+id, nil, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "GET", "/sessions/"+id+"/full", nil, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "POST", "/sessions/"+id+"/touch", map[string]any{"at": t0}, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "POST", "/sessions/"+id+"/git", map[string]any{"origin": "o"}, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "GET", "/transcript-lines/count?session="+id, nil, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "GET", "/subagents?session="+id, nil, http.StatusBadRequest, KindInvalid)
	}
	for _, id := range []string{"", "a/b", "../x", `a\b`, "/abs"} {
		mustFail(t, h, accountA, "PUT", "/sessions", session.Session{SessionID: id, LastSeen: t0}, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{{SessionID: id}}, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "PUT", "/subagent-lines", session.SubagentLine{SessionID: id, SubagentID: "a"}, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "PUT", "/blobs", session.Blob{SessionID: id, BlobType: "t", Name: "n"}, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "POST", "/transcript-lines/query", session.LineQuery{SessionID: id}, http.StatusBadRequest, KindInvalid)
		mustFail(t, h, accountA, "POST", "/blobs/query", map[string]any{"session_id": id}, http.StatusBadRequest, KindInvalid)
	}
	if found := docsOf(t, h, accountA, "POST", "/sessions/find", session.SessionQuery{}); len(found) != 0 {
		t.Errorf("an unsafe id was stored: %v", found)
	}
}

func TestUnauthorizedSafetyNet(t *testing.T) {
	h, _ := newHandler(t, Options{})
	req := httptest.NewRequest("GET", Prefix+"/sessions/s1", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("status %d, WWW-Authenticate %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
	mustFail(t, h, "", "GET", "/sessions/s1", nil, http.StatusUnauthorized, KindUnauthorized)
	mustFail(t, h, "", "PUT", "/sessions", session.Session{SessionID: "s1", LastSeen: t0}, http.StatusUnauthorized, KindUnauthorized)
	mustFail(t, h, "", "GET", "/nowhere", nil, http.StatusUnauthorized, KindUnauthorized)

	// Without an Account func nothing is served.
	none := Handler(memsession.New(), Options{})
	mustFail(t, none, accountA, "GET", "/sessions/s1", nil, http.StatusUnauthorized, KindUnauthorized)
	denied := Handler(memsession.New(), Options{Account: func(*http.Request) (string, bool) { return accountA, false }})
	mustFail(t, denied, accountA, "GET", "/sessions/s1", nil, http.StatusUnauthorized, KindUnauthorized)
}

func TestUnknownRoute(t *testing.T) {
	h, _ := newHandler(t, Options{})
	mustFail(t, h, accountA, "GET", "/nowhere", nil, http.StatusNotFound, KindNotFound)
	mustFail(t, h, accountA, "DELETE", "/sessions/s1", nil, http.StatusNotFound, KindNotFound)
	mustFail(t, h, accountA, "GET", "/sessions", nil, http.StatusNotFound, KindNotFound)
}

// failingStore fails every operation a test exercises after construction.
type failingStore struct {
	session.Store
	err error
}

func (f failingStore) GetSession(context.Context, string, string) (session.Doc, error) {
	return nil, f.err
}

func (f failingStore) InsertHookEvent(context.Context, session.Doc) error { return f.err }

func (f failingStore) UpsertSession(context.Context, session.Session) error { return f.err }

func (f failingStore) SetGitInfoIfMissing(context.Context, string, string, string, string) error {
	return f.err
}

func TestStoreFailureIs502(t *testing.T) {
	boom := errors.New("connection reset")
	h := Handler(failingStore{Store: memsession.New(), err: boom}, Options{Account: headerAccount})
	status, env := call(t, h, accountA, "GET", "/sessions/s1", nil)
	if status != http.StatusBadGateway || env.Error == nil || env.Error.Kind != KindStore || !strings.Contains(env.Error.Message, "connection reset") {
		t.Errorf("status %d, error %+v", status, env.Error)
	}
	mustFail(t, h, accountA, "PUT", "/sessions", session.Session{SessionID: "s1", LastSeen: t0}, http.StatusBadGateway, KindStore)
	status, env = call(t, h, accountA, "POST", "/hook-events", []session.Doc{{"session_id": "s1"}, {"session_id": "s1"}})
	if status != http.StatusBadGateway || env.Error == nil || !strings.Contains(env.Error.Message, "inserted 0 of 2") {
		t.Errorf("status %d, error %+v", status, env.Error)
	}
	mustFail(t, h, accountA, "POST", "/sessions/s1/git", map[string]any{"origin": "o"}, http.StatusBadGateway, KindStore)
}

// ctxStore refuses writes whose context is already done, as a database
// driver does.
type ctxStore struct{ session.Store }

func (c ctxStore) UpsertSession(ctx context.Context, s session.Session) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.Store.UpsertSession(ctx, s)
}

func TestWritesIgnoreClientCancellation(t *testing.T) {
	// A client that hangs up mid-request must not turn a committed write into
	// a retry, so writes run detached from the request's cancellation.
	st := memsession.New()
	h := Handler(ctxStore{st}, Options{Account: headerAccount})
	body, _ := json.Marshal(session.Session{SessionID: "s1", LastSeen: t0})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("PUT", Prefix+"/sessions", bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set(accountHeader, accountA)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := st.GetSession(context.Background(), accountA, "s1"); err != nil {
		t.Errorf("session not stored: %v", err)
	}
}

// replaySpy records whether each write it sees is marked as a replay.
type replaySpy struct {
	session.Store
	mu   sync.Mutex
	seen []bool
}

func (r *replaySpy) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	r.mu.Lock()
	r.seen = append(r.seen, session.IsReplay(ctx))
	r.mu.Unlock()
	return r.Store.UpsertTranscriptLines(ctx, lines)
}

func TestReplayHeaderMarksTheWrite(t *testing.T) {
	spy := &replaySpy{Store: memsession.New()}
	h := Handler(spy, Options{Account: headerAccount})
	send := func(value string) int {
		body, _ := json.Marshal([]session.TranscriptLine{line("s1", 0)})
		req := httptest.NewRequest("PUT", Prefix+"/transcript-lines", bytes.NewReader(body))
		req.Header.Set(accountHeader, accountA)
		if value != "" {
			req.Header.Set(ReplayHeader, value)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := send("1"); code != http.StatusOK {
		t.Fatalf("replay: status %d", code)
	}
	if code := send(""); code != http.StatusOK {
		t.Fatalf("plain: status %d", code)
	}
	for _, bad := range []string{"0", "true", "yes", " 1", "11"} {
		if code := send(bad); code != http.StatusBadRequest {
			t.Errorf("%s %q: status %d, want 400", ReplayHeader, bad, code)
		}
	}
	if len(spy.seen) != 2 || !spy.seen[0] || spy.seen[1] {
		t.Fatalf("replay marks %v, want [true false]", spy.seen)
	}
}

// Over the transport too, a replay-marked delete publishes session.deleted.
func TestReplayHeaderNeverHidesDeletes(t *testing.T) {
	rec := &deletedRecorder{}
	st := sessionevents.Wrap(memsession.New(), rec, sessionevents.Options{})
	h := Handler(st, Options{Account: headerAccount})
	putSession(t, h, accountA, session.Session{SessionID: "s1", LastSeen: t0})
	body, _ := json.Marshal(map[string]any{"sessionIds": []string{"s1"}})
	req := httptest.NewRequest("POST", Prefix+"/sessions/delete", bytes.NewReader(body))
	req.Header.Set(accountHeader, accountA)
	req.Header.Set(ReplayHeader, "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if rec.n() != 1 {
		t.Fatalf("a replay-marked delete published %d session.deleted", rec.n())
	}
}

type deletedRecorder struct {
	mu  sync.Mutex
	got int
}

func (r *deletedRecorder) Publish(e events.CloudEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e.Type == "cloud.clued.session.deleted" {
		r.got++
	}
}

func (r *deletedRecorder) n() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.got
}

func TestCapabilitiesAdvertiseTheAgent(t *testing.T) {
	h, _ := newHandler(t, Options{})
	var got Capabilities
	mustOK(t, h, accountA, "GET", "/capabilities", nil, &got)
	if !got.Agent {
		t.Errorf("capabilities = %+v, want agent true", got)
	}
	mustFail(t, h, "", "GET", "/capabilities", nil, http.StatusUnauthorized, KindUnauthorized)
}

func TestAgentFilterAndFieldPassThrough(t *testing.T) {
	h, _ := newHandler(t, Options{})
	putSession(t, h, accountA, session.Session{SessionID: "cx", Agent: session.AgentCodex, LastSeen: t0})
	putSession(t, h, accountA, session.Session{SessionID: "cc", LastSeen: t0})
	found := docsOf(t, h, accountA, "POST", "/sessions/find", map[string]any{"agents": []string{"codex"}})
	if len(found) != 1 || found[0]["session_id"] != "cx" || found[0]["agent"] != "codex" {
		t.Errorf("agents filter found %v", found)
	}
}

func TestCapabilitiesAdvertiseAgentEventsAndVersion(t *testing.T) {
	h, _ := newHandler(t, Options{Version: "9.8.7"})
	var got session.Capabilities
	mustOK(t, h, accountA, "GET", "/capabilities", nil, &got)
	want := session.Capabilities{Agent: true, AgentEvents: 1, Version: "9.8.7"}
	if got != want {
		t.Fatalf("capabilities = %+v, want %+v", got, want)
	}
}

func TestCapabilityFollowsTheOption(t *testing.T) {
	for on, want := range map[bool]int{true: session.TranscriptLinesVersion, false: 0} {
		h, _ := newHandler(t, Options{TranscriptLines: on})
		var got map[string]any
		mustOK(t, h, accountA, "GET", "/capabilities", nil, &got)
		if got["transcriptLines"] != float64(want) {
			t.Errorf("with the option %v transcriptLines = %v, want %d", on, got["transcriptLines"], want)
		}
	}
}

func TestOriginalsRoute(t *testing.T) {
	const path = "/transcript-lines/originals"
	h, _ := newHandler(t, Options{TranscriptLines: true})
	codex := func(seq int, text string) session.TranscriptLine {
		l := line("s1", seq)
		l.Agent, l.Cwd, l.Original = "codex", "/work/shop", text
		if err := json.Unmarshal([]byte(text), &l.Line); err != nil {
			t.Fatal(err)
		}
		return l
	}
	masked := codex(1, `{ "b":1, "a":"<é>" }`)
	masked.OriginalBytes = 99
	mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{codex(0, `{"seq":0}`), masked, line("s1", 2)}, nil)
	sub := subBatch(1)
	sub[0].Line, sub[0].Original = map[string]any{"sub": 0}, `{"sub":0}`
	mustOK(t, h, accountA, "PUT", "/subagent-lines", sub, nil)

	read := func(account string, body any) (out []session.OriginalLine) {
		t.Helper()
		mustOK(t, h, account, "POST", path, body, &out)
		if out == nil {
			t.Errorf("%v: null, want a list", body)
		}
		return out
	}
	want := []session.OriginalLine{{Seq: 0, Original: `{"seq":0}`}, {Seq: 1, Original: `{ "b":1, "a":"<é>" }`, OriginalBytes: 99}, {Seq: 2}}
	if got := read(accountA, map[string]any{"sessionId": "s1"}); !reflect.DeepEqual(got, want) {
		t.Errorf("originals = %+v, want %+v", got, want)
	}
	if got := read(accountA, map[string]any{"sessionId": "s1", "fromSeq": 1, "limit": 1}); !reflect.DeepEqual(got, want[1:2]) {
		t.Errorf("one line from 1 = %+v, want %+v", got, want[1:2])
	}
	if got := read(accountA, map[string]any{"sessionId": "s1", "subagentId": sub[0].SubagentID}); len(got) != 1 || got[0].Original != `{"sub":0}` {
		t.Errorf("originals of the subagent = %+v", got)
	}
	// Another account's token reads nothing, whatever account it names.
	if got := read(accountB, map[string]any{"sessionId": "s1", "accountId": accountA, "AccountID": accountA}); len(got) != 0 {
		t.Errorf("another account reads %+v", got)
	}

	var raw []map[string]any
	mustOK(t, h, accountA, "POST", path, map[string]any{"sessionId": "s1", "fromSeq": 2}, &raw)
	if want := []map[string]any{{"seq": 2.0, "original": ""}}; !reflect.DeepEqual(raw, want) {
		t.Errorf("a line without an original = %v, want %v", raw, want)
	}

	// An answer ends at 4 MiB, but has a line.
	for seq, size := range []int{5 << 20, 3 << 20, 1 << 20, 2} {
		l := codex(seq, `"`+strings.Repeat("x", size-2)+`"`)
		l.SessionID = "big"
		mustOK(t, h, accountA, "PUT", "/transcript-lines", []session.TranscriptLine{l}, nil)
	}
	for from, want := range map[int]int{0: 1, 1: 2, 3: 1} {
		if got := read(accountA, map[string]any{"sessionId": "big", "fromSeq": from}); len(got) != want {
			t.Errorf("%d lines from %d, want %d", len(got), from, want)
		}
	}

	mustFail(t, h, accountA, "POST", path, map[string]any{"sessionId": "../s1"}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, accountA, "POST", path, map[string]any{"sessionId": "s1", "subagentId": "a/b"}, http.StatusBadRequest, KindInvalid)
	mustFail(t, h, "", "POST", path, map[string]any{"sessionId": "s1"}, http.StatusUnauthorized, KindUnauthorized)
	without, _ := newHandler(t, Options{})
	mustFail(t, without, accountA, "POST", path, map[string]any{"sessionId": "s1"}, http.StatusNotFound, KindNotFound)
}

// The client compares the number with what it sent, so a line that a policy
// of the server drops counts as well: it would be sent again for good.
func TestWriteAnswerNamesTheOriginals(t *testing.T) {
	inner := memsession.New()
	exclude, _ := redact.NewPaths([]string{"/private"})
	h := Handler(redact.Wrap(inner, nil, exclude), Options{Account: headerAccount, TranscriptLines: true})
	codex := func(sid string, seq int, cwd, text string) session.TranscriptLine {
		l := line(sid, seq)
		l.Agent, l.Cwd, l.Original = "codex", cwd, text
		return l
	}
	lines := []session.TranscriptLine{codex("s1", 0, "/work", "{}"), codex("s1", 1, "/work", ""), line("s1", 2), codex("s2", 0, "/private/shop", "{}")}
	subs := make([]session.SubagentLine, len(lines))
	for i, l := range lines {
		subs[i] = session.SubagentLine{SessionID: l.SessionID, SubagentID: "a", Seq: l.Seq, Line: l.Line, Agent: l.Agent, Cwd: l.Cwd, Original: l.Original}
	}
	for _, c := range []struct {
		path string
		body any
		want map[string]any
	}{
		{"/transcript-lines", lines, map[string]any{"upserted": 4.0, "originals": 2.0}},
		{"/transcript-lines", lines[2:3], map[string]any{"upserted": 1.0, "originals": 0.0}},
		{"/subagent-lines", subs, map[string]any{"upserted": 4.0, "originals": 2.0}},
		{"/subagent-lines", subs[0], map[string]any{"upserted": 1.0, "originals": 1.0}},
	} {
		var got map[string]any
		mustOK(t, h, accountA, "PUT", c.path, c.body, &got)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("PUT %s = %v, want %v", c.path, got, c.want)
		}
	}
	if n, err := inner.CountTranscriptLines(context.Background(), accountA, "s2"); err != nil || n != 0 {
		t.Errorf("%d lines of the excluded folder are stored, %v", n, err)
	}
}
