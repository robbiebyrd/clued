package export_test

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/restore"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const (
	account = "acc"
	secret  = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123"
)

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func seed(t *testing.T, st session.Store, id, project string) {
	t.Helper()
	must(t, st.UpsertSession(ctx, session.Session{SessionID: id, AccountID: account, ProjectPath: project, Cwd: project, GitOrigin: "git@github.com:me/r.git", LastSeen: time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC)}))
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		{SessionID: id, Seq: 0, AccountID: account, Line: map[string]any{"type": "user", "sessionId": id, "cwd": project, "message": map[string]any{"role": "user", "content": "use the key " + secret}}},
		{SessionID: id, Seq: 1, AccountID: account, Line: map[string]any{"type": "assistant", "sessionId": id, "cwd": project, "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "Done <ok> & tested."}}}}},
	}))
	must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: id, SubagentID: "agent-a", Seq: 0, AccountID: account, Line: map[string]any{"type": "user", "n": 1.0}}))
	must(t, st.UpsertBlob(ctx, session.Blob{SessionID: id, BlobType: "tool-result", Name: "r.txt", Content: "output " + secret, Encoding: "utf8", AccountID: account}))
	must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": id, "account_id": account, "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}, "created_at": time.Now(),
		"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Bash", "kind": "shell", "command": "ls"}}}))
}

// load is what a raw zip holds of a session, as import reads it.
func load(t *testing.T, st session.Store, account, id string) (b export.Bundle, err error) {
	t.Helper()
	res, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{id}, Format: export.Zip, Raw: true, Out: filepath.Join(t.TempDir(), "out.zip")})
	if err == nil {
		must(t, json.Unmarshal([]byte(unzipped(t, res.Path)["session.json"]), &b))
	}
	return b, err
}

func lines(t *testing.T, st session.Store, id string) []any {
	t.Helper()
	docs, err := st.TranscriptLines(ctx, session.LineQuery{AccountID: account, SessionID: id})
	must(t, err)
	out := make([]any, len(docs))
	for i, d := range docs {
		raw, _ := json.Marshal(d["line"])
		var v any
		_ = json.Unmarshal(raw, &v)
		out[i] = v
	}
	return out
}

func TestMarkdownAndHTMLAreRedactedByDefault(t *testing.T) {
	st := memsession.New()
	seed(t, st, "s1", "/repo")
	dir := t.TempDir()
	for _, f := range []string{export.Markdown, export.HTML, export.JSONL} {
		out := filepath.Join(dir, "s1."+f)
		res, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"s1"}, Format: f, Out: out})
		must(t, err)
		raw, err := os.ReadFile(res.Path)
		must(t, err)
		if strings.Contains(string(raw), secret) || !strings.Contains(string(raw), "[REDACTED:api-key]") || !res.Redacted {
			t.Errorf("%s export is not redacted: %s", f, raw)
		}
		if info, _ := os.Stat(out); info.Mode().Perm() != 0o600 {
			t.Errorf("%s export mode = %v, want 0600", f, info.Mode().Perm())
		}
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "s1.html"))
	if !strings.Contains(string(raw), "Done &lt;ok&gt; &amp; tested.") {
		t.Error("the HTML does not escape the conversation")
	}
	if _, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"s1"}, Format: export.Markdown, Out: filepath.Join(dir, "s1.md")}); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Errorf("an existing file was replaced: %v", err)
	}
	res, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"s1"}, Format: export.Markdown, Out: filepath.Join(dir, "s1.md"), Force: true, Raw: true})
	must(t, err)
	if raw, _ := os.ReadFile(res.Path); !strings.Contains(string(raw), secret) || res.Redacted {
		t.Error("--raw did not keep the original")
	}
}

func TestAZipRoundTripsThroughImport(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) { zipRoundTrip(t, st) })
}

func zipRoundTrip(t *testing.T, st session.Store) {
	seed(t, st, "s1", "/repo/a")
	seed(t, st, "s2", "/repo/b")
	seed(t, st, "s3", "/other")
	out := filepath.Join(t.TempDir(), "all.zip")
	res, err := export.Run(ctx, st, account, export.Options{ProjectPathRe: "^/repo/", Format: export.Zip, Out: out, Raw: true})
	must(t, err)
	if !reflect.DeepEqual(res.Sessions, []string{"s1", "s2"}) && !reflect.DeepEqual(res.Sessions, []string{"s2", "s1"}) {
		t.Fatalf("zip sessions = %v", res.Sessions)
	}
	zr, err := zip.OpenReader(out)
	must(t, err)
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	zr.Close()
	for _, want := range []string{"s1/session.json", "s1/s1.jsonl", "s1/s1.md", "s2/session.json"} {
		if !strings.Contains(strings.Join(names, " "), want) {
			t.Errorf("the zip lacks %s: %v", want, names)
		}
	}

	fresh := memsession.New()
	imported, err := export.Import(ctx, fresh, account, out)
	must(t, err)
	if len(imported.Sessions) != 2 || imported.Lines != 4 || imported.Blobs != 2 || imported.HookEvents != 2 || imported.Subagents != 2 {
		t.Errorf("imported = %+v", imported)
	}
	for _, id := range []string{"s1", "s2"} {
		if !reflect.DeepEqual(lines(t, fresh, id), lines(t, st, id)) {
			t.Errorf("%s lines differ after the round trip", id)
		}
		got, err := fresh.GetSession(ctx, account, id)
		must(t, err)
		if got["git_origin"] != "git@github.com:me/r.git" {
			t.Errorf("%s session = %v", id, got)
		}
		blobs, _ := fresh.Blobs(ctx, account, id)
		if len(blobs) != 1 || blobs[0]["content"] != "output "+secret {
			t.Errorf("%s blobs = %v", id, blobs)
		}
	}
	// A second import changes nothing (no duplicate hook events).
	again, err := export.Import(ctx, fresh, account, out)
	must(t, err)
	events, _ := fresh.BashEvents(ctx, session.CommandQuery{AccountID: account, PatternRe: "."})
	if again.HookEvents != 0 || len(events) != 2 {
		t.Errorf("a second import added hook events: %d imported, %d stored", again.HookEvents, len(events))
	}
}

// The agents of workflows are in the zip under their ids, and a restore of what
// was imported puts them back into the folders of their runs.
func TestAZipKeepsTheAgentsOfWorkflows(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		seed(t, st, "s1", "/repo")
		for _, id := range []string{"wf_1.agent-a", "wf_2.agent-a"} {
			must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: id, AccountID: account, Line: map[string]any{"of": id}}))
			must(t, st.UpsertBlob(ctx, session.Blob{SessionID: "s1", BlobType: "subagent-meta", Name: id + ".meta.json", Content: id, Encoding: "utf8", AccountID: account}))
		}
		out := filepath.Join(t.TempDir(), "s1.zip")
		_, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"s1"}, Format: export.Zip, Out: out})
		must(t, err)
		fresh := memsession.New()
		imported, err := export.Import(ctx, fresh, account, out)
		must(t, err)
		if imported.Subagents != 3 || imported.Blobs != 3 {
			t.Errorf("imported = %+v", imported)
		}
		tmp := t.TempDir()
		_, err = restore.Session(ctx, fresh, account, restore.Args{SessionID: "s1", ProjectsDir: tmp}, t.TempDir())
		must(t, err)
		for _, run := range []string{"wf_1", "wf_2"} {
			dir := filepath.Join(tmp, "-repo", "s1", "subagents", "workflows", run)
			for name, want := range map[string]string{"agent-a.jsonl": `{"of":"` + run + `.agent-a"}` + "\n", "agent-a.meta.json": run + ".agent-a"} {
				if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
					t.Errorf("%s of %s: %q %v", name, run, got, err)
				}
			}
		}
	})
}

// A session whose account id changed during capture ("unknown" until the
// login) is exported with the current account's part only.
func TestAnExportHoldsOnlyTheCurrentAccountsPart(t *testing.T) {
	sessiontest.EachRestampStore(t, func(t *testing.T, st session.Store) {
		for i, id := range []string{"unknown", account} {
			must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: id, LastSeen: time.Date(2026, 10, 14, 9, i, 0, 0, time.UTC)}))
			must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Seq: i, AccountID: id, Line: map[string]any{"type": "user"}}}))
			must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "agent-" + id, AccountID: id, Line: map[string]any{"type": "user"}}))
			must(t, st.UpsertBlob(ctx, session.Blob{SessionID: "s1", BlobType: "tool-result", Name: id, Content: "x", Encoding: "utf8", AccountID: id}))
			must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": id, "hook_event_name": id, "created_at": time.Now()}))
		}
		b, err := load(t, st, account, "s1")
		must(t, err)
		if len(b.TranscriptLines) != 1 || len(b.SubagentLines) != 1 || len(b.Blobs) != 1 || len(b.HookEvents) != 1 {
			t.Fatalf("bundle holds %d lines, %d subagent lines, %d blobs, %d hook events, want 1 of each",
				len(b.TranscriptLines), len(b.SubagentLines), len(b.Blobs), len(b.HookEvents))
		}
		if b.SubagentLines[0]["subagent_id"] != "agent-"+account || b.Blobs[0]["name"] != account || b.HookEvents[0]["hook_event_name"] != account {
			t.Errorf("the bundle holds another account's part: %v", b)
		}
		if _, err := load(t, st, "unknown", "s1"); !errors.Is(err, session.ErrNotFound) {
			t.Errorf("an export for the earlier account: err = %v, want ErrNotFound", err)
		}
	})
}

// A session the store holds under another account is not imported, and says
// so by its absence; the export's other sessions are.
func TestImportLeavesOutASessionTheStoreHoldsForAnotherAccount(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		from := memsession.New()
		seed(t, from, "s1", "/repo")
		seed(t, from, "s2", "/repo")
		out := filepath.Join(t.TempDir(), "sessions.zip")
		_, err := export.Run(ctx, from, account, export.Options{SessionIDs: []string{"s1", "s2"}, Format: export.Zip, Out: out, Raw: true})
		must(t, err)
		must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "another", Cwd: "/theirs", LastSeen: time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC)}))

		for i, wantEvents := range []int{1, 0} {
			got, err := export.Import(ctx, st, account, out)
			must(t, err)
			if !reflect.DeepEqual(got.Sessions, []string{"s2"}) || got.Lines != 2 || got.HookEvents != wantEvents {
				t.Errorf("import %d = %+v, want s2 alone with %d hook events", i, got, wantEvents)
			}
		}
		if n, err := st.CountTranscriptLines(ctx, account, "s1"); err != nil || n != 0 {
			t.Errorf("lines of the session left out: %d, %v", n, err)
		}
		theirs, err := st.GetSession(ctx, "another", "s1")
		must(t, err)
		if theirs["cwd"] != "/theirs" {
			t.Errorf("the other account's session changed: %v", theirs)
		}
	})
}

// sentLines keeps the lines a store is given.
type sentLines struct {
	session.Store
	lines    []session.TranscriptLine
	subagent []session.SubagentLine
}

func (s *sentLines) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	s.lines = append(s.lines, lines...)
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func (s *sentLines) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	s.subagent = append(s.subagent, l)
	return s.Store.UpsertSubagentLine(ctx, l)
}

// A write of a line removes the agent it does not name, so an import must
// name it: without it a Codex line becomes one of Claude Code. The folder
// goes with it, because a server refuses such a line without one.
func TestImportKeepsTheAgentOfALine(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
		st := linestore.Wrap(inner)
		seed(t, st, "s1", "/work/shop")
		codex := map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": "done"}}}}
		must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Seq: 2, AccountID: account, Line: codex, Agent: session.AgentCodex, Cwd: "/work/shop"}}))
		must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "agent-a", Seq: 1, AccountID: account, Line: codex, Agent: session.AgentCodex, Cwd: "/work/shop"}))
		out := filepath.Join(t.TempDir(), "s1.zip")
		_, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"s1"}, Format: export.Zip, Out: out})
		must(t, err)

		sent := &sentLines{Store: st}
		_, err = export.Import(ctx, sent, account, out)
		must(t, err)
		if len(sent.lines) != 3 || len(sent.subagent) != 2 {
			t.Fatalf("the import wrote %d and %d lines, want 3 and 2", len(sent.lines), len(sent.subagent))
		}
		check := func(seq int, agent, cwd string, codex bool) {
			t.Helper()
			want := [2]string{}
			if codex {
				want = [2]string{session.AgentCodex, "/work/shop"}
			}
			if got := [2]string{agent, cwd}; got != want {
				t.Errorf("line %d is sent with agent and cwd %q, want %q", seq, got, want)
			}
		}
		for _, l := range sent.lines {
			check(l.Seq, l.Agent, l.Cwd, l.Seq == 2)
		}
		for _, l := range sent.subagent {
			check(l.Seq, l.Agent, l.Cwd, l.Seq == 1)
		}
		for collection, seq := range map[string]string{"transcript_lines": "2", "subagent_lines": "1"} {
			docs, err := inner.Unenriched(ctx, collection, "none", 0)
			must(t, err)
			for _, d := range docs {
				isCodex := fmt.Sprint(d["seq"]) == seq
				if native := d.Map("agent_line")["native"]; (d["agent"] == session.AgentCodex) != isCodex || (native == "response_item:message") != isCodex {
					t.Errorf("%s %v after the import: agent %v, native type %v", collection, d["seq"], d["agent"], native)
				}
			}
		}
	})
}

// A line too large for the store it goes to is counted and left out, and the
// rest of the session is imported.
func TestSessionGoesOn(t *testing.T) {
	st := memsession.New()
	seed(t, st, "s1", "/repo/a")
	big := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": strings.Repeat("x", 5000)}}
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		{SessionID: "s1", Seq: 2, AccountID: account, Line: big},
		{SessionID: "s1", Seq: 3, AccountID: account, Line: map[string]any{"type": "user", "n": 3.0}}}))
	must(t, st.UpsertSubagentLines(ctx, []session.SubagentLine{
		{SessionID: "s1", SubagentID: "agent-a", Seq: 1, AccountID: account, Line: big},
		{SessionID: "s1", SubagentID: "agent-b", Seq: 1, AccountID: account, Line: map[string]any{"type": "user", "n": 2.0}}}))
	out := filepath.Join(t.TempDir(), "s1.zip")
	_, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"s1"}, Format: export.Zip, Out: out})
	must(t, err)

	fresh := memsession.New()
	got, err := export.Import(ctx, linestore.Wrap(sessiontest.WithLineLimit(fresh, 4096)), account, out)
	must(t, err)
	want := export.Imported{Sessions: []string{"s1"}, Lines: 3, Subagents: 2, Blobs: 1, HookEvents: 1, TooLarge: 2}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("imported = %+v, want %+v", got, want)
	}
	if n := len(lines(t, fresh, "s1")); n != 3 {
		t.Errorf("%d lines are stored, want 3", n)
	}
	for tooLarge, want := range map[int]bool{2: true, 0: false} {
		raw, err := json.Marshal(export.Imported{TooLarge: tooLarge})
		must(t, err)
		if strings.Contains(string(raw), `"too_large":2`) != want || strings.Contains(string(raw), "too_large") != want {
			t.Errorf("%d too large = %s", tooLarge, raw)
		}
	}
}

// writeSizes are the lines of each transcript write.
type writeSizes struct {
	session.Store
	sizes []int
}

func (s *writeSizes) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	s.sizes = append(s.sizes, len(lines))
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func TestImportCutsBatches(t *testing.T) {
	part := fmt.Sprintf(`{"text":%q}`, strings.Repeat("x", linebatch.MaxBytes*2/5)) + "\n"
	path := filepath.Join(t.TempDir(), "s1.jsonl")
	must(t, os.WriteFile(path, []byte(strings.Repeat("{}\n", linebatch.MaxLines+1)+part+part+part), 0o600))
	st := &writeSizes{Store: memsession.New()}
	got, err := export.Import(ctx, st, account, path)
	must(t, err)
	if got.Lines != linebatch.MaxLines+4 || !reflect.DeepEqual(st.sizes, []int{500, 3, 1}) {
		t.Errorf("imported %d lines in batches of %v, want 504 in 500, 3 and 1", got.Lines, st.sizes)
	}
}

func TestAJSONLRoundTripsThroughImport(t *testing.T) {
	st := memsession.New()
	seed(t, st, "11111111-2222-3333-4444-555555555555", "/repo")
	out := filepath.Join(t.TempDir(), "transcript.jsonl")
	_, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"11111111-2222-3333-4444-555555555555"}, Format: export.JSONL, Out: out, Raw: true})
	must(t, err)
	fresh := memsession.New()
	imported, err := export.Import(ctx, fresh, account, out)
	must(t, err)
	if len(imported.Sessions) != 1 || imported.Sessions[0] != "11111111-2222-3333-4444-555555555555" || imported.Lines != 2 {
		t.Fatalf("imported = %+v", imported)
	}
	if !reflect.DeepEqual(lines(t, fresh, imported.Sessions[0]), lines(t, st, imported.Sessions[0])) {
		t.Error("lines differ after the JSONL round trip")
	}
	got, _ := fresh.GetSession(ctx, account, imported.Sessions[0])
	if got["project_path"] != "/repo" {
		t.Errorf("the project was not read from the lines' cwd: %v", got)
	}
}

func TestAJSONLImportKeepsTheTranscriptsTimes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "22222222-3333-4444-5555-666666666666.jsonl")
	body := `{"type":"user","cwd":"/repo","timestamp":"2026-10-14T09:00:00.000Z","message":{"role":"user","content":"hi"}}
{"type":"assistant","timestamp":"2026-10-14T09:42:10.500Z","message":{"role":"assistant","content":[{"type":"text","text":"hello"}]}}
{"type":"summary","summary":"no timestamp here"}
`
	must(t, os.WriteFile(path, []byte(body), 0o600))
	st := memsession.New()
	imported, err := export.Import(ctx, st, account, path)
	must(t, err)
	got, err := st.GetSession(ctx, account, imported.Sessions[0])
	must(t, err)
	start, end := time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC), time.Date(2026, 10, 14, 9, 42, 10, 500e6, time.UTC)
	if at, _ := got["started_at"].(time.Time); !at.Equal(start) {
		t.Errorf("started_at = %v, want %v", got["started_at"], start)
	}
	if at, _ := got["last_seen"].(time.Time); !at.Equal(end) {
		t.Errorf("last_seen = %v, want %v", got["last_seen"], end)
	}
}

func TestRunRefusesWhatItCannotWrite(t *testing.T) {
	st := memsession.New()
	seed(t, st, "s1", "/repo")
	seed(t, st, "s2", "/repo")
	dir := t.TempDir()
	if _, err := export.Run(ctx, st, account, export.Options{ProjectPathRe: "repo", Format: export.Markdown, Out: filepath.Join(dir, "x.md")}); err == nil || !strings.Contains(err.Error(), "2 sessions match") {
		t.Errorf("two sessions to Markdown: %v", err)
	}
	if _, err := export.Run(ctx, st, account, export.Options{ProjectPathRe: "nothing", Format: export.Zip, Out: filepath.Join(dir, "x.zip")}); err != export.ErrNoSessions {
		t.Errorf("nothing selected: %v", err)
	}
	if _, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"nope"}, Format: export.Markdown}); err == nil {
		t.Error("a missing session exported")
	}
	if _, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"s1"}, Format: "pdf"}); err == nil {
		t.Error("format pdf accepted")
	}
}

// TestAnExportMasksBehindAnEscapeAndInKeys: of a session stored without
// masking, no format shows a credential that follows a written escape or
// stands in a key, and no entry gets lost.
func TestAnExportMasksBehindAnEscapeAndInKeys(t *testing.T) {
	made := "sk-" + "TESTFAKE" + strings.Repeat("0a", 10)
	const mask = "[REDACTED:api-key]"
	call := func(first, second, held string) map[string]any {
		return map[string]any{"type": "assistant", "sessionId": "s1", "cwd": "/repo", "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "text", "text": `It printed {"log":"start\n` + held + `\nend"}`},
			map[string]any{"type": "tool_use", "id": "t", "name": "Bash", "input": map[string]any{"command": `printf 'a\n` + held + `'`, "env": map[string]any{first: "one", second: "two"}}},
		}}}
	}
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		seed(t, st, "s1", "/repo")
		must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Seq: 2, AccountID: account, Line: call(made+"a", made+"b", made)}}))
		must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "agent-a", Seq: 1, AccountID: account, Line: call(made+"a", made+"b", made)}))
		must(t, st.UpsertBlob(ctx, session.Blob{SessionID: "s1", BlobType: "tool-result", Name: "j.txt", Content: `"\n` + made + `"`, Encoding: "utf8", AccountID: account}))
		must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": account, "hook_event_name": "PostToolUse", "tool_name": "T",
			"tool_input": map[string]any{made: `\t` + made}, "created_at": time.Now()}))
		dir := t.TempDir()
		for _, f := range []string{export.Markdown, export.HTML, export.JSONL, export.Zip} {
			res, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{"s1"}, Format: f, Out: filepath.Join(dir, "s1."+f)})
			must(t, err)
			files := map[string]string{}
			if f == export.Zip {
				zr, err := zip.OpenReader(res.Path)
				must(t, err)
				for _, file := range zr.File {
					r, err := file.Open()
					must(t, err)
					raw, err := io.ReadAll(r)
					must(t, err)
					files[file.Name] = string(raw)
				}
				zr.Close()
			} else {
				raw, err := os.ReadFile(res.Path)
				must(t, err)
				files[f] = string(raw)
			}
			for name, text := range files {
				if strings.Contains(text, made) || !strings.Contains(text, mask) {
					t.Errorf("%s is not masked: %s", name, text)
				}
			}
		}
		fresh := memsession.New()
		_, err := export.Import(ctx, fresh, account, filepath.Join(dir, "s1.zip"))
		must(t, err)
		if got, want := lines(t, fresh, "s1")[2], call(mask, mask+" (2)", mask); !reflect.DeepEqual(got, any(want)) {
			t.Errorf("the line reads %v, want %v", got, want)
		}
	})
}
