package export_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest/remotetest"
)

// seedWhole stores a session with something in every list, for the account and
// under the same id for another one when shared: n transcript lines, every
// second one then the other account's.
func seedWhole(t *testing.T, st session.Store, id, agent string, n int, shared bool) {
	t.Helper()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	host := &session.HostInfo{Hostname: "h", UID: 501}
	owners := []string{account}
	if shared {
		owners = []string{"another", account} // the session is the last one's
	}
	for _, owner := range owners {
		must(t, st.UpsertSession(ctx, session.Session{SessionID: id, AccountID: owner, Agent: agent, Cwd: "/repo", ProjectPath: "/repo", Host: host, LastSeen: at}))
	}
	owner := func(i int) string { return owners[i%len(owners)] }
	original := func(i int) (map[string]any, string, int) {
		line := map[string]any{"type": "response_item", "n": float64(i), "text": "é <&> " + strings.Repeat("x", i%7)}
		if agent == "" {
			return line, "", 0
		}
		raw, _ := json.Marshal(line)
		return line, " " + string(raw), 9000 * (i % 2)
	}
	var lines []session.TranscriptLine
	for i := range n {
		line, text, length := original(i)
		l := session.TranscriptLine{SessionID: id, Seq: i * 3, AccountID: owner(i), Agent: agent, Cwd: "/repo", Line: line, Original: text, OriginalBytes: length, Host: host}
		if i%5 == 0 {
			l.Redacted = []string{"rule"}
		}
		lines = append(lines, l)
	}
	must(t, st.UpsertTranscriptLines(ctx, lines))
	for i := range 12 {
		line, text, length := original(i)
		must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: id, SubagentID: fmt.Sprintf("agent-%d", 11-i%3), Seq: i, AccountID: owner(i), Agent: agent, Cwd: "/repo", Line: line, Original: text, OriginalBytes: length, Host: host}))
	}
	for i := range n {
		must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": id, "account_id": owner(i), "hook_event_name": "PreToolUse", "n": i,
			"tool_input": map[string]any{"command": "ls <a>"}, "created_at": at.Add(time.Duration(i*7919%n) * time.Millisecond / 3)}))
	}
	if n > 0 {
		must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": id, "account_id": account, "hook_event_name": "no time"}))
	}
	for i := range 3 {
		must(t, st.UpsertBlob(ctx, session.Blob{SessionID: id, AccountID: owner(i), BlobType: "tool-result", Name: fmt.Sprintf("b%d", 3-i), Content: "content", Encoding: "utf8"}))
	}
	for _, col := range []string{"transcript_lines", "subagent_lines"} {
		pending, err := st.Unenriched(ctx, col, "usage", 100)
		must(t, err)
		for i, d := range pending {
			if i%2 == 0 {
				must(t, st.SetEnrichment(ctx, col, d["_id"], "usage", session.Doc{"message_id": "m", "input_tokens": 7}))
			} else {
				must(t, st.SetEnrichmentFailure(ctx, col, d["_id"], "usage", "no", at))
			}
		}
	}
}

// inOneAnswer is the bundle as an export made it from GET /sessions/{id}/full,
// as JSON.
func inOneAnswer(t *testing.T, st session.Store, id string) string {
	t.Helper()
	full, err := st.FullSession(ctx, account, id)
	must(t, err)
	want := map[string]any{"format": export.Format}
	for _, list := range []string{"transcript_lines", "subagent_lines", "hook_events"} {
		want[list] = append([]session.Doc{}, full.Docs(list)...)
		delete(full, list)
	}
	delete(full, "blobs")
	want["session"] = full
	want["blobs"], err = st.Blobs(ctx, account, id)
	must(t, err)
	for _, list := range []string{"transcript_lines", "subagent_lines"} {
		for _, l := range want[list].([]session.Doc) {
			if agent, _ := l.String("agent"); agent == "" {
				continue
			}
			subagent, _ := l.String("subagent_id")
			seq, err := strconv.Atoi(fmt.Sprint(l["seq"]))
			must(t, err)
			page, err := st.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: id, SubagentID: subagent, FromSeq: seq, Limit: 1})
			must(t, err)
			l["original"] = page[0].Original
			if page[0].OriginalBytes > 0 {
				l["original_bytes"] = page[0].OriginalBytes
			}
		}
	}
	return genericJSON(t, want)
}

func genericJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	must(t, err)
	var generic any
	must(t, json.Unmarshal(raw, &generic))
	raw, err = json.MarshalIndent(generic, "", " ")
	must(t, err)
	return string(raw)
}

func TestABundleReadInPartsIsTheSame(t *testing.T) {
	sessiontest.EachRestampStore(t, func(t *testing.T, st session.Store) {
		for _, c := range []struct {
			name, agent string
			lines       int
			shared      bool
		}{
			{"claude-code", "", 1203, false},
			{"codex", session.AgentCodex, 1203, false},
			{"shared", "", 1203, true},
			{"codex-shared", session.AgentCodex, 1203, true},
			{"one-page", "", 500, false},
			{"empty", "", 0, false},
		} {
			seedWhole(t, st, c.name, c.agent, c.lines, c.shared)
			want := inOneAnswer(t, st, c.name)
			for _, old := range []bool{false, true} {
				srv := remotetest.New(t, st, account)
				srv.Old = old
				b, err := export.Load(ctx, srv.Store(0), account, c.name)
				must(t, err)
				if got := genericJSON(t, b); got != want {
					t.Errorf("%s, a server from before the parts %v: the bundle differs%s", c.name, old, firstDifference(got, want))
				}
				full := remotetest.Count(srv.Requests(), "GET /sessions/"+c.name+"/full")
				if old && full != 1 || !old && full != 0 {
					t.Errorf("%s, a server from before the parts %v: %d requests for the whole session", c.name, old, full)
				}
			}
			b, err := export.Load(ctx, st, account, c.name)
			must(t, err)
			if got := genericJSON(t, b); got != want {
				t.Errorf("%s, a local store: the bundle differs%s", c.name, firstDifference(got, want))
			}
		}
	})
}

func firstDifference(got, want string) string {
	a, b := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return fmt.Sprintf(" at line %d: %q, want %q", i, a[i], b[i])
		}
	}
	return fmt.Sprintf(": %d lines, want %d", len(a), len(b))
}

// TestALargeSessionOnASlowConnection: every request has a second, and all of
// the session in one answer would take more than two.
func TestALargeSessionOnASlowConnection(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		const n, perSecond, limit = 5000, 10 << 20, time.Second
		must(t, st.UpsertSession(ctx, session.Session{SessionID: "large", AccountID: account, Cwd: "/repo", LastSeen: time.Now()}))
		text := strings.Repeat("x", 5000)
		var lines []session.TranscriptLine
		for i := range n {
			lines = append(lines, session.TranscriptLine{SessionID: "large", Seq: i, AccountID: account, Line: map[string]any{"text": text}})
		}
		must(t, st.UpsertTranscriptLines(ctx, lines))
		srv := remotetest.New(t, st, account)
		srv.BytesPerSecond = perSecond
		b, err := export.Load(ctx, srv.Store(limit), account, "large")
		must(t, err)
		if len(b.TranscriptLines) != n {
			t.Errorf("the export has %d lines, want %d", len(b.TranscriptLines), n)
		}
		for i, l := range b.TranscriptLines {
			if l["seq"] != i {
				t.Fatalf("line %d has seq %v", i, l["seq"])
			}
		}
		for _, r := range srv.Requests() {
			if r.Bytes > 4<<20 {
				t.Errorf("%s answered %d bytes", r.Route, r.Bytes)
			}
		}
	})
}

// TestLinesThatArriveDuringAnExport: each of the first requests for lines
// comes after new ones were stored, at the end and among those already read.
func TestLinesThatArriveDuringAnExport(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		seedWhole(t, st, "live", "", 1203, false) // every third seq
		srv := remotetest.New(t, st, account)
		added, requests := 1203, 0
		srv.Before = func(r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/transcript-lines/query") {
				return
			}
			if requests++; requests > 4 {
				return
			}
			var more []session.TranscriptLine
			for i := range 10 {
				more = append(more,
					session.TranscriptLine{SessionID: "live", Seq: (requests*10+i)*3 + 1, AccountID: account, Line: map[string]any{"late": true}},
					session.TranscriptLine{SessionID: "live", Seq: 5000 + requests*10 + i, AccountID: account, Line: map[string]any{"new": true}})
			}
			must(t, st.UpsertTranscriptLines(ctx, more))
			added += len(more)
		}
		b, err := export.Load(ctx, srv.Store(0), account, "live")
		must(t, err)
		if requests < 3 {
			t.Fatalf("%d requests for lines: nothing arrived between them", requests)
		}
		all, err := st.TranscriptLines(ctx, session.LineQuery{AccountID: account, SessionID: "live"})
		must(t, err)
		if len(all) != added || len(b.TranscriptLines) != added {
			t.Fatalf("the export has %d lines and the store %d, want %d", len(b.TranscriptLines), len(all), added)
		}
		for i, l := range b.TranscriptLines {
			if fmt.Sprint(l["seq"]) != fmt.Sprint(all[i]["seq"]) {
				t.Fatalf("line %d has seq %v, want %v", i, l["seq"], all[i]["seq"])
			}
		}
	})
}
