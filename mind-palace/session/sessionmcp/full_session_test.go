package sessionmcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest/remotetest"
)

// pageOfWhole is a page of get_full_session as cut from the whole session: the
// sections wanted, from the offsets of the cursor. doc is the whole session in
// generic JSON.
func pageOfWhole(t *testing.T, doc map[string]any, wanted []string, maxTokens int, cursor string) string {
	t.Helper()
	cur, err := query.DecodeCursor(cursor, "get_full_session")
	must(t, err)
	if cursor != "" {
		wanted = nil
		for _, s := range session.FullLists {
			if _, ok := cur.Sections[s]; ok {
				wanted = append(wanted, s)
			}
		}
	}
	meta := map[string]any{}
	for k, v := range doc {
		if !slices.Contains(session.FullLists, k) {
			meta[k] = v
		}
	}
	out := maps.Clone(meta)
	share := max((query.Budget(maxTokens, query.DefaultReadTokens)-query.Tokens(meta))/len(wanted), query.MinTokens)
	next, cut := map[string]int{}, false
	for _, s := range wanted {
		items := doc[s].([]any)
		offset := min(cur.Sections[s], len(items))
		kept, truncated := query.Fit(items[offset:], share)
		out[s] = kept
		cut = cut || truncated
		if truncated && offset+len(kept) < len(items) {
			next[s] = offset + len(kept)
		}
	}
	if cut {
		out["truncated"] = true
	}
	if len(next) > 0 {
		out["next"] = query.Cursor{Tool: "get_full_session", Sections: next}.Encode()
	}
	raw, err := json.Marshal(out)
	must(t, err)
	return string(raw)
}

// seedSections stores a session with several subagents, items of all sizes, one
// too large for a page at the end of a section, and events of the same time.
func seedSections(t *testing.T, st session.Store) {
	t.Helper()
	ctx := context.Background()
	seedSession(t, st, account, "parts", "/repo", "")
	size := func(i, last int) string {
		if i == last {
			return strings.Repeat("y", 20000)
		}
		return strings.Repeat("x", i*37%900)
	}
	host := &session.HostInfo{Hostname: "h"}
	var lines []session.TranscriptLine
	for i := range 130 {
		lines = append(lines, session.TranscriptLine{SessionID: "parts", Seq: i, AccountID: account, Host: host, Line: map[string]any{"type": "user", "text": size(i, 129)}})
	}
	must(t, st.UpsertTranscriptLines(ctx, lines))
	for i := range 90 {
		must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "parts", SubagentID: fmt.Sprintf("agent-%d", i%4), Seq: i, AccountID: account, Host: host, Line: map[string]any{"text": size(i, 40)}}))
	}
	for i := range 130 {
		must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": "parts", "account_id": account, "hook_event_name": "Stop", "n": i, "text": size(i, 7), "created_at": t0.Add(time.Duration(i/3) * time.Second)}))
	}
	for i := range 25 {
		must(t, st.UpsertBlob(ctx, session.Blob{SessionID: "parts", AccountID: account, BlobType: "tool-result", Name: fmt.Sprintf("b%02d", i), Content: "content", Encoding: "utf8"}))
	}
}

// TestAPageOfAFullSessionIsReadInParts: every page is what the whole session
// would give, and the whole session is not asked for.
func TestAPageOfAFullSessionIsReadInParts(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		st := storeUnderTest
		seedSections(t, st)
		seedSession(t, st, account, "nothing", "/repo", "")
		lists := map[string]string{"transcript": "transcript_lines", "subagents": "subagent_lines", "blobs": "blobs", "hook_events": "hook_events"}
		served := remotetest.New(t, st, account)
		released := remotetest.New(t, st, account)
		released.Old = true
		for _, c := range []struct {
			name  string
			store session.Store
			srv   *remotetest.Server
		}{{"local", st, nil}, {"remote", served.Store(0), served}, {"a server from before the parts", released.Store(0), released}} {
			cs := connectClient(t, newTools(c.store, session.Config{}).Server(), nil)
			for _, id := range []string{"parts", "nothing"} {
				full, err := st.FullSession(context.Background(), account, id)
				must(t, err)
				doc := query.Generic(full).(map[string]any)
				for _, sections := range [][]string{nil, {"transcript"}, {"subagents"}, {"hook_events"}, {"blobs"}, {"hook_events", "transcript"}} {
					wanted := session.FullLists
					if sections != nil {
						wanted = nil
						for _, s := range sections {
							wanted = append(wanted, lists[s])
						}
					}
					small := 9000 // a page of one section is longer than what is read at once
					if sections == nil {
						small = 2500
					}
					for _, maxTokens := range []int{small, 60000} {
						what := fmt.Sprintf("%s, %s, sections %v, max_tokens %d", c.name, id, sections, maxTokens)
						cursor := ""
						for page := 0; ; page++ {
							args := obj{"session_id": id, "max_tokens": maxTokens, "cursor": cursor}
							if sections != nil {
								args["sections"] = sections
							}
							got, want := text(t, call(t, cs, "get_full_session", args)), pageOfWhole(t, doc, wanted, maxTokens, cursor)
							if got != want {
								t.Fatalf("%s, page %d:\n%.600s\nwant\n%.600s", what, page, got, want)
							}
							var next struct{ Next string }
							must(t, json.Unmarshal([]byte(got), &next))
							if cursor = next.Next; cursor == "" {
								break
							}
						}
						if c.srv == nil {
							continue
						}
						whole := remotetest.Count(c.srv.Requests(), "GET /sessions/"+id+"/full")
						if inParts := !c.srv.Old || !slices.Contains(wanted, "hook_events") && !slices.Contains(wanted, "blobs"); inParts && whole > 0 {
							t.Errorf("%s: the whole session was asked for %d times", what, whole)
						}
					}
				}
			}
			wantError(t, call(t, cs, "get_full_session", obj{"session_id": "missing"}), session.ErrNotFound.Error())
		}
	})
}

// TestAPageWithASubagentOfAnotherProgram: the session API answers no request
// that names its id. The ids are asked for once for a page that can be read
// without the whole list.
func TestAPageWithASubagentOfAnotherProgram(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		st := storeUnderTest
		for id, subagent := range map[string]string{"named": "a", "unsafe": "a/b"} {
			seedSession(t, st, account, id, "/repo", "")
			for _, s := range []string{subagent, "c"} {
				must(t, st.UpsertSubagentLine(context.Background(), session.SubagentLine{SessionID: id, SubagentID: s, AccountID: account, Line: map[string]any{"type": "user"}}))
			}
			full, err := st.FullSession(context.Background(), account, id)
			must(t, err)
			want := pageOfWhole(t, query.Generic(full).(map[string]any), session.FullLists, 0, "")
			for _, old := range []bool{false, true} {
				srv := remotetest.New(t, st, account)
				srv.Old = old
				cs := connectClient(t, newTools(srv.Store(0), session.Config{}).Server(), nil)
				if got := text(t, call(t, cs, "get_full_session", obj{"session_id": id})); got != want {
					t.Errorf("%s, a server from before the parts %v:\n%.600s\nwant\n%.600s", id, old, got, want)
				}
				if n := remotetest.Count(srv.Requests(), "GET /subagents?session="+id); !old && id == "named" && n != 1 {
					t.Errorf("the ids of the subagents were asked for %d times", n)
				}
			}
		}
	})
}

// TestAPageAsksForLittle: the size of what a page asks for is that of the page.
func TestAPageAsksForLittle(t *testing.T) {
	eachStore(t, func(t *testing.T) {
		st := storeUnderTest
		seedSession(t, st, account, "long", "/repo", "")
		var lines []session.TranscriptLine
		for i := range 1500 {
			lines = append(lines, session.TranscriptLine{SessionID: "long", Seq: i, AccountID: account, Line: map[string]any{"text": strings.Repeat("x", 1000)}})
		}
		must(t, st.UpsertTranscriptLines(context.Background(), lines))
		srv := remotetest.New(t, st, account)
		cs := connectClient(t, newTools(srv.Store(0), session.Config{}).Server(), nil)
		page := okJSON[obj](t, call(t, cs, "get_full_session", obj{"session_id": "long"}))
		okJSON[obj](t, call(t, cs, "get_full_session", obj{"session_id": "long", "cursor": page["next"]}))
		total := 0
		for _, r := range srv.Requests() {
			total += r.Bytes
		}
		if total > 300_000 {
			t.Errorf("two pages asked for %d bytes", total)
		}
	})
}
