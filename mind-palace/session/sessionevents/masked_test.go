package sessionevents

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/render"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// TestDamagedInputShowsNoCredential: readers show the input of a call as it
// was written when it is no JSON object. A credential in it can follow a
// written escape, whose last letter hides where the credential starts. It is
// masked at capture, so no reader shows it, and search masks it in any case.
func TestDamagedInputShowsNoCredential(t *testing.T) {
	const word = "MADEUP"
	secret := "sk-" + strings.Repeat(word, 5)
	// Cut off, so it is no JSON; the \n in it is a backslash and an n.
	damaged := `{"cmd":"cat <<X\n` + secret + `\nX`
	claude := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":%q}]}}`
	call := `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":%q}}`
	refused := `{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":%q}}`
	mcp := `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","id":"exec-1","server":"abacus","tool":"add","status":"failed","arguments":%q,"error":{"message":"no such pebble"}}}}`
	command := `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c2","command":["bash","-lc",%q],"status":"failed","exit_code":1}}}`
	for _, c := range []struct {
		agent      string
		lines      []string
		calls, bad int // the readable lines, and those that are errors
	}{
		{session.AgentClaudeCode, []string{fmt.Sprintf(claude, damaged)}, 1, 0},
		{session.AgentCodex, []string{fmt.Sprintf(call, damaged), fmt.Sprintf(refused, "Error: cannot parse "+damaged), fmt.Sprintf(mcp, damaged), fmt.Sprintf(command, `printf 'a\n`+secret+`'`)}, 4, 2},
	} {
		for _, masked := range []bool{true, false} {
			r := newRig(t)
			st, err := redact.FromConfig(linestore.Wrap(r.s), session.Config{RedactAtCapture: &masked})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: acct, Agent: c.agent, GitOrigin: orig, LastSeen: t0}); err != nil {
				t.Fatal(err)
			}
			var ls []session.TranscriptLine
			for i, l := range c.lines {
				ls = append(ls, session.TranscriptLine{SessionID: sid, Seq: i, AccountID: acct, Agent: c.agent, Line: tail.DecodeLine(l)})
			}
			if err := st.UpsertTranscriptLines(ctx, ls); err != nil {
				t.Fatal(err)
			}
			if err := enrich.Pass(ctx, st, []session.Enricher{enrichers.ErrorFlag, enrichers.SearchText}, slog.New(slog.DiscardHandler)); err != nil {
				t.Fatal(err)
			}
			r.clk.Advance(time.Second)

			svc := &query.Service{Store: st, AccountID: acct}
			hits, err := svc.FindErrors(ctx, query.FindErrorsArgs{SessionID: sid})
			if err != nil {
				t.Fatal(err)
			}
			lines, err := st.TranscriptLines(ctx, session.LineQuery{AccountID: acct, SessionID: sid})
			if err != nil {
				t.Fatal(err)
			}
			var search []string
			for _, l := range lines {
				text, _ := l.Map("enrichments")["search-text"].(string)
				search = append(search, text)
			}
			excerpts := data(t, r.rec.all()[0])["lines"].([]any)
			page := render.Build(render.Input{Session: session.Doc{}, Lines: lines})
			if len(hits) != c.bad || len(search) != c.calls || len(excerpts) != c.calls || len(page.Turns) == 0 {
				t.Fatalf("%s: %d errors, %d search texts, %d excerpts, %d turns", c.agent, len(hits), len(search), len(excerpts), len(page.Turns))
			}
			shown := map[string]string{"search text": fmt.Sprint(search)}
			if masked {
				shown["the excerpts"] = fmt.Sprint(excerpts)
				shown["the page"], shown["the HTML page"] = string(render.Markdown(page)), string(render.HTML(page))
				if c.bad > 0 {
					shown["find_errors"] = fmt.Sprint(hits)
				}
			}
			for reader, text := range shown {
				// Without a mask the reader did not show the input at all.
				if strings.Contains(text, word) || !strings.Contains(text, "[REDACTED:api-key]") {
					t.Errorf("%s, masked at capture %v: %s has\n%s", c.agent, masked, reader, text)
				}
			}
		}
	}
}
