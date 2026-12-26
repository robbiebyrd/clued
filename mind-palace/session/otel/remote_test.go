package otel_test

import (
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/otel"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest/remotetest"
)

// TestATraceReadsOnlyItsParts: the spans are those of the whole session, and
// neither that nor the subagents and blobs are asked for.
func TestATraceReadsOnlyItsParts(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		seed(t, st, "s1")
		for i := range 700 { // more than a page of lines and of events
			must(t, st.InsertHookEvent(ctx, ev("s1", "PreToolUse", 13*time.Second+time.Duration(i)*time.Millisecond, session.Doc{"tool_name": "Bash", "tool_use_id": time.Duration(i).String()})))
		}
		var lines []session.TranscriptLine
		for i := range 700 {
			lines = append(lines, session.TranscriptLine{SessionID: "s1", Seq: 10 + i, AccountID: account, Line: map[string]any{"type": "user"}})
		}
		must(t, st.UpsertTranscriptLines(ctx, lines))
		must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "a1", AccountID: account, Line: map[string]any{"type": "user"}}))
		must(t, st.UpsertBlob(ctx, session.Blob{SessionID: "s1", AccountID: account, BlobType: "tool-result", Name: "b", Content: "x", Encoding: "utf8"}))

		full, err := st.FullSession(ctx, account, "s1")
		must(t, err)
		tr := otel.Build(account, full)
		var body map[string]any
		must(t, json.Unmarshal(otel.Request(tr, nil, tr.Spans), &body))
		want := &collector{requests: []map[string]any{body}}

		for _, old := range []bool{false, true} {
			c, sink := newCollector(t)
			srv := remotetest.New(t, st, account)
			srv.Old = old
			_, err = (&otel.Exporter{Endpoint: sink.URL, StateDir: t.TempDir()}).ExportSession(ctx, srv.Store(0), account, "s1")
			must(t, err)
			if got := byID(t, c); got != byID(t, want) {
				t.Errorf("a server from before the parts %v: the spans differ:\n%.500s\nwant\n%.500s", old, got, byID(t, want))
			}
			requests := srv.Requests()
			if full := remotetest.Count(requests, "GET /sessions/s1/full"); (full > 0) != old {
				t.Errorf("a server from before the parts %v: %d requests for the whole session", old, full)
			}
			if n := remotetest.Count(requests, "GET /subagents?session=s1") + remotetest.Count(requests, "POST /blobs/query"); n > 0 {
				t.Errorf("%d requests for subagents or blobs", n)
			}
		}
	})
}

// byID is every span as JSON, in the order of their ids.
func byID(t *testing.T, c *collector) string {
	t.Helper()
	spans := c.spans()
	sort.Slice(spans, func(i, j int) bool { return spans[i]["spanId"].(string) < spans[j]["spanId"].(string) })
	raw, err := json.Marshal(spans)
	must(t, err)
	return string(raw)
}
