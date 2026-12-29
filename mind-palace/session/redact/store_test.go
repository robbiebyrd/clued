package redact_test

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/agentstore"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex/codextest"
	"github.com/robbiebyrd/clued/mind-palace/session/catchup"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/ingest"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const account = "acc"

var secrets = []string{
	"sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123",
	"AKIAABCDEFGHIJKLMNOP",
	"ghp_0123456789abcdefghijklmnopqrstuvwxyzAB",
	"my private diary",
}

func writeJSONL(t *testing.T, path string, lines ...map[string]any) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	var b strings.Builder
	for _, l := range lines {
		raw, err := json.Marshal(l)
		must(t, err)
		b.Write(raw)
		b.WriteByte('\n')
	}
	must(t, os.WriteFile(path, []byte(b.String()), 0o644))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// capture runs a session through the code a hook runs (ingest for the hook
// events, catchup for the transcript, subagent and tool-result files) into
// the store, and returns everything the store then holds for it as JSON.
func capture(t *testing.T, store session.Store, cwd string) string {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	projects := filepath.Join(dir, "projects")
	sid := "11111111-2222-3333-4444-555555555555"
	transcript := filepath.Join(projects, "-repo", sid+".jsonl")
	writeJSONL(t, transcript,
		map[string]any{"type": "summary", "summary": "set the key " + secrets[0]},
		map[string]any{"type": "ai-title", "aiTitle": "rotate " + secrets[0], "sessionId": sid},
		map[string]any{"type": "user", "cwd": cwd, "sessionId": sid, "message": map[string]any{"role": "user", "content": "use " + secrets[1] + " and <private>my private diary</private>"}},
		map[string]any{"type": "assistant", "cwd": cwd, "sessionId": sid, "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "gh auth login --with-token " + secrets[2]}},
		}}},
	)
	writeJSONL(t, filepath.Join(projects, "-repo", sid, "subagents", "agent-a.jsonl"),
		map[string]any{"type": "user", "cwd": cwd, "message": map[string]any{"role": "user", "content": "the key is " + secrets[0]}})
	must(t, os.MkdirAll(filepath.Join(projects, "-repo", sid, "tool-results"), 0o755))
	must(t, os.WriteFile(filepath.Join(projects, "-repo", sid, "tool-results", "t1.txt"), []byte("AWS_ACCESS_KEY_ID="+secrets[1]), 0o644))

	svc := &ingest.Service{Store: store, AccountID: account, WALPath: filepath.Join(dir, "wal"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, ev := range []session.Doc{
		{"session_id": sid, "hook_event_name": "SessionStart", "cwd": cwd, "transcript_path": transcript},
		{"session_id": sid, "hook_event_name": "PreToolUse", "cwd": cwd, "tool_name": "Bash", "tool_input": map[string]any{"command": "export GITHUB_TOKEN=" + secrets[2]}},
		{"session_id": sid, "hook_event_name": "UserPromptSubmit", "cwd": cwd, "prompt": "remember " + secrets[0]},
	} {
		if _, err := svc.Handle(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := catchup.Run(ctx, store, catchup.Paths{SessionID: sid, AccountID: account, Transcript: transcript, ProjectsDir: projects, FileHistoryDir: filepath.Join(dir, "fh")}, filepath.Join(dir, "state")); err != nil {
		t.Fatal(err)
	}
	var all []any
	if full, err := store.FullSession(ctx, account, sid); err == nil {
		all = append(all, full)
	}
	lines, err := store.TranscriptLines(ctx, session.LineQuery{AccountID: account, SessionID: sid})
	must(t, err)
	blobs, err := store.Blobs(ctx, account, sid)
	must(t, err)
	subs, err := store.SubagentLines(ctx, account, sid, "agent-a")
	must(t, err)
	events, err := store.BashEvents(ctx, session.CommandQuery{AccountID: account, PatternRe: "."})
	must(t, err)
	all = append(all, lines, blobs, subs, events)
	raw, err := json.Marshal(session.JSONTimes(all))
	must(t, err)
	return string(raw)
}

func TestNoStoredDocumentHoldsASeededSecret(t *testing.T) {
	on := true
	inner := memsession.New()
	store, err := redact.FromConfig(inner, session.Config{RedactAtCapture: &on})
	must(t, err)
	stored := capture(t, store, "/repo")
	for _, s := range secrets {
		if strings.Contains(stored, s) {
			t.Errorf("the store holds %q", s)
		}
	}
	for _, mark := range []string{"[REDACTED:api-key]", "[REDACTED:aws-key]", "[REDACTED:github-token]", "[PRIVATE]", `"redacted":["`} {
		if !strings.Contains(stored, mark) {
			t.Errorf("the store holds no %s", mark)
		}
	}
	if !strings.Contains(stored, `"title":"rotate [REDACTED:api-key]"`) {
		t.Error("the store holds no masked title")
	}
	// What was captured is still there: the session, its lines, the blob.
	if !strings.Contains(stored, `"t1.txt"`) || !strings.Contains(stored, `"agent-a"`) || !strings.Contains(stored, `"seq":2`) {
		t.Errorf("capture lost documents: %s", stored)
	}
}

// What is between an opening tag and the closing tag that pairs with it, or the
// end of the text, reaches no part of the store.
func TestNestedAndUnclosedPrivateSpansAreNotStored(t *testing.T) {
	ctx := context.Background()
	on := true
	store, err := redact.FromConfig(memsession.New(), session.Config{RedactAtCapture: &on})
	must(t, err)
	const (
		sid  = "s1"
		text = "open <private>hidden1 <private>hidden2</private> hidden3\nhidden4</private> between <private>hidden5\nhidden6"
		want = "open [PRIVATE] between [PRIVATE]"
	)
	line := map[string]any{"type": "user", "cwd": "/repo", "message": map[string]any{"role": "user", "content": text}}
	original, err := json.Marshal(line)
	must(t, err)
	must(t, store.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: account, Cwd: "/repo"}))
	must(t, store.SetSessionMeta(ctx, account, sid, session.Doc{"title": text}))
	must(t, store.InsertHookEvent(ctx, session.Doc{"session_id": sid, "account_id": account, "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]any{"command": text}}))
	must(t, store.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: sid, AccountID: account, Seq: 1, Line: line, Original: string(original)}}))
	must(t, store.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: sid, AccountID: account, SubagentID: "a", Seq: 1, Line: line}))
	must(t, store.UpsertBlob(ctx, session.Blob{SessionID: sid, AccountID: account, BlobType: "tool-result", Name: "t.txt", Content: text, Encoding: "utf8"}))

	full, err := store.FullSession(ctx, account, sid)
	must(t, err)
	lines, err := store.TranscriptLines(ctx, session.LineQuery{AccountID: account, SessionID: sid})
	must(t, err)
	subs, err := store.SubagentLines(ctx, account, sid, "a")
	must(t, err)
	blobs, err := store.Blobs(ctx, account, sid)
	must(t, err)
	events, _ := full["hook_events"].([]session.Doc)
	for name, stored := range map[string]any{"session": full, "transcript line": lines, "subagent line": subs, "blob": blobs, "hook event": events} {
		raw, err := json.Marshal(session.JSONTimes(stored))
		must(t, err)
		if strings.Contains(string(raw), "hidden") {
			t.Errorf("%s: private text is stored: %s", name, raw)
		}
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s: no %q in %s", name, want, raw)
		}
	}
}

// A file's private lines are strings of their own in the patch of an edit, and
// no form in which a line or an event is stored has one of them.
func TestNoPrivateLineOfAnEditIsStored(t *testing.T) {
	ctx := context.Background()
	on := true
	inner := memsession.New()
	store, err := redact.FromConfig(linestore.Wrap(inner), session.Config{RedactAtCapture: &on})
	must(t, err)
	const sid = "s1"
	result := map[string]any{"filePath": "/repo/a.txt", "structuredPatch": []any{
		map[string]any{"oldStart": 1.0, "oldLines": 4.0, "newStart": 1.0, "newLines": 4.0, "lines": []any{" shown1", " <private>", " hidden1", "-hidden2", "+hidden3"}},
		map[string]any{"oldStart": 9.0, "oldLines": 4.0, "newStart": 9.0, "newLines": 4.0, "lines": []any{" hidden4", "-hidden5</private>", "+hidden6</private>", " shown2"}},
	}}
	line := map[string]any{"type": "user", "cwd": "/repo", "toolUseResult": result, "message": map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "done"}}}}
	raw, err := json.Marshal(line)
	must(t, err)
	must(t, store.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: account, Cwd: "/repo"}))
	must(t, store.InsertHookEvent(ctx, session.Doc{"session_id": sid, "account_id": account, "hook_event_name": "PostToolUse", "tool_name": "Edit", "tool_input": map[string]any{"file_path": "/repo/a.txt"}, "tool_response": result}))
	must(t, store.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: sid, AccountID: account, Seq: 1, Line: line, Original: string(raw)}}))
	must(t, store.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: sid, AccountID: account, SubagentID: "a", Seq: 1, Line: line, Original: string(raw)}))
	_, err = store.InsertOtelEvents(ctx, []session.OtelEvent{{SessionID: sid, AccountID: account, Attributes: session.Doc{"result": result}}})
	must(t, err)

	full, err := store.FullSession(ctx, account, sid)
	must(t, err)
	lines, err := store.TranscriptLines(ctx, session.LineQuery{AccountID: account, SessionID: sid})
	must(t, err)
	subs, err := store.SubagentLines(ctx, account, sid, "a")
	must(t, err)
	original, err := store.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: sid})
	must(t, err)
	subOriginal, err := store.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: sid, SubagentID: "a"})
	must(t, err)
	for name, stored := range map[string]any{"session": full, "hook event": full["hook_events"], "transcript line": lines, "subagent line": subs, "original": original, "original of a subagent": subOriginal} {
		raw, err := json.Marshal(session.JSONTimes(stored))
		must(t, err)
		if strings.Contains(string(raw), "hidden") {
			t.Errorf("%s: a private line is stored: %s", name, raw)
		}
		for _, want := range []string{"shown1", "shown2", "+[PRIVATE]", "-[PRIVATE]"} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("%s: no %q in %s", name, want, raw)
			}
		}
	}
}

// The same for Codex, whose edit is a diff in one string: as an item, as the
// event of the legacy mode, and as what is made of either line.
func TestNoPrivateLineOfACodexEditIsStored(t *testing.T) {
	ctx := context.Background()
	on := true
	for name, line := range map[string]string{
		"item":   `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","id":"exec-1","status":"completed","stdout":"Success.","changes":CHANGES}}}`,
		"legacy": `{"type":"event_msg","payload":{"type":"patch_apply_end","call_id":"exec-1","stdout":"Success.","success":true,"status":"completed","changes":CHANGES}}`,
	} {
		t.Run(name, func(t *testing.T) {
			raw := strings.Replace(line, "CHANGES", `{"/repo/a.txt":{"type":"update","unified_diff":"@@ -1,5 +1,6 @@\n shown1\n <private>\n hidden1\n-hidden2</private>\n+hidden3\n+hidden4</private>\n shown2\n","move_path":null},`+
				`"/repo/b.txt":{"type":"update","unified_diff":"@@ -7 +7 @@\n-shown3\n+shown4\n","move_path":null}}`, 1)
			const want = "@@ -1,5 +1,6 @@\n shown1\n [PRIVATE]\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n shown2\n@@ -7 +7 @@\n-shown3\n+shown4\n"
			var parsed any
			must(t, json.Unmarshal([]byte(raw), &parsed))
			inner := memsession.New()
			store, err := redact.FromConfig(linestore.Wrap(inner), session.Config{RedactAtCapture: &on})
			must(t, err)
			must(t, store.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Agent: session.AgentCodex, Cwd: "/repo", Seq: 1, Line: parsed, Original: raw}}))
			must(t, store.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", AccountID: account, Agent: session.AgentCodex, Cwd: "/repo", SubagentID: "a", Seq: 1, Line: parsed, Original: raw}))
			original, err := store.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: "s1"})
			must(t, err)
			subOriginal, err := store.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: "s1", SubagentID: "a"})
			must(t, err)
			stored := map[string]any{"original": original, "original of a subagent": subOriginal}
			for _, collection := range []string{"transcript_lines", "subagent_lines"} {
				docs, err := inner.Unenriched(ctx, collection, enrichers.ToolResultDetailEnricher.Name, 0)
				must(t, err)
				if len(docs) != 1 {
					t.Fatalf("%d %s", len(docs), collection)
				}
				detail, err := enrichers.ToolResultDetailEnricher.Enrich(ctx, docs[0], nil)
				must(t, err)
				stored[collection], stored["detail of "+collection] = docs[0], detail
				d := detail.(enrichers.ToolResultDetail)
				if d.LinesAdded != 3 || d.LinesRemoved != 2 || d.Diff != want {
					t.Errorf("%s: %+v", collection, d)
				}
			}
			for name, v := range stored {
				raw, err := json.Marshal(session.JSONTimes(v))
				must(t, err)
				if strings.Contains(string(raw), "hidden") {
					t.Errorf("%s: a private line is stored: %s", name, raw)
				}
				for _, shown := range []string{"shown1", "shown2", "shown3", "shown4", "+[PRIVATE]", "-[PRIVATE]"} {
					if !strings.Contains(string(raw), shown) {
						t.Errorf("%s: no %q in %s", name, shown, raw)
					}
				}
			}
		})
	}
}

// Codex records the patch that the model wrote too, in the tool call and in the
// events of the hooks. No form of either that is stored, and nothing that is
// made of them, has a private line, and the edit still counts as it was.
func TestNoPrivateLineOfACodexPatchIsStored(t *testing.T) {
	ctx := context.Background()
	on := true
	const (
		patch  = "*** Begin Patch\n*** Update File: a.txt\n@@\n shown1\n <private>\n-hidden1</private>\n+hidden2\n+hidden3</private>\n shown2\n*** Add File: b.txt\n+shown3\n*** End Patch"
		masked = "*** Begin Patch\n*** Update File: a.txt\n@@\n shown1\n [PRIVATE]\n-[PRIVATE]\n+[PRIVATE]\n+[PRIVATE]\n shown2\n*** Add File: b.txt\n+shown3\n*** End Patch"
	)
	inner := memsession.New()
	redacting, err := redact.FromConfig(linestore.Wrap(inner), session.Config{RedactAtCapture: &on})
	must(t, err)
	store := agentstore.Wrap(redacting, adapters.Default())
	must(t, store.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, Cwd: "/repo"}))
	for _, name := range []string{"PreToolUse", "PostToolUse"} {
		must(t, store.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": account, "clued_agent": session.AgentCodex, "cwd": "/repo", "turn_id": "t",
			"hook_event_name": name, "tool_name": "apply_patch", "tool_use_id": "c1", "tool_input": map[string]any{"command": patch}}))
	}
	line := map[string]any{"type": "response_item", "payload": map[string]any{"type": "custom_tool_call", "call_id": "c1", "name": "apply_patch", "input": patch}}
	raw, err := json.Marshal(line)
	must(t, err)
	must(t, store.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Agent: session.AgentCodex, Cwd: "/repo", Seq: 1, Line: line, Original: string(raw)}}))
	must(t, store.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", AccountID: account, Agent: session.AgentCodex, Cwd: "/repo", SubagentID: "a", Seq: 1, Line: line, Original: string(raw)}))

	original, err := store.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: "s1"})
	must(t, err)
	subOriginal, err := store.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: "s1", SubagentID: "a"})
	must(t, err)
	stored := map[string]any{"original": original, "original of a subagent": subOriginal}
	for collection, count := range map[string]int{"hook_events": 2, "transcript_lines": 1, "subagent_lines": 1} {
		docs, err := inner.Unenriched(ctx, collection, "none", 0) // with the neutral record of a line
		must(t, err)
		if len(docs) != count {
			t.Fatalf("%d %s", len(docs), collection)
		}
		for i, doc := range docs {
			stored[fmt.Sprint(collection, " ", i)] = doc
		}
		if collection != "hook_events" {
			continue
		}
		for _, doc := range docs {
			if got := doc.Map("tool_input")["command"]; got != masked {
				t.Errorf("tool_input.command = %q", got)
			}
			if files, _ := doc.Map("agent_event").Map("tool")["files"].([]any); len(files) != 2 {
				t.Errorf("agent_event = %v", doc["agent_event"])
			}
			if doc["hook_event_name"] != "PostToolUse" {
				continue
			}
			stats, err := enrichers.EditDiffStatsV2.Enrich(ctx, doc, nil)
			must(t, err)
			unmasked := maps.Clone(doc)
			unmasked["tool_input"] = map[string]any{"command": patch}
			want, err := enrichers.EditDiffStatsV2.Enrich(ctx, unmasked, nil)
			must(t, err)
			if !reflect.DeepEqual(stats, want) {
				t.Errorf("the edit counts as %v, want %v", stats, want)
			}
		}
	}
	for name, v := range stored {
		raw, err := json.Marshal(session.JSONTimes(v))
		must(t, err)
		if strings.Contains(string(raw), "hidden") {
			t.Errorf("%s: a private line is stored: %s", name, raw)
		}
		for _, shown := range []string{"shown1", "shown2", "shown3", "+[PRIVATE]", "-[PRIVATE]"} {
			if !strings.Contains(string(raw), shown) {
				t.Errorf("%s: no %q in %s", name, shown, raw)
			}
		}
	}
}

// In its default mode Codex calls apply_patch from a script for its tool exec.
// Of the script nothing after the opening tag is stored, in no form, and all
// that is made of the masked line can be made of a script that is cut off.
func TestNoPrivateLineOfACodexScriptIsStored(t *testing.T) {
	ctx := context.Background()
	on := true
	const patch = `"*** Begin Patch\n*** Update File: a.txt\n@@\n shown1\n <private>\n-hidden1</private>\n+hidden2\n+hidden3\n*** End Patch"`
	const masked = `"*** Begin Patch\n*** Update File: a.txt\n@@\n shown1\n [PRIVATE]`
	for name, c := range map[string]struct{ script, want string }{
		"a constant":  {`const patch = ` + patch + `;` + "\n" + `const r = await tools.apply_patch(patch); text(r); text("hidden4");`, `const patch = ` + masked},
		"in the call": {`text(await tools.apply_patch(` + patch + `));` + "\n" + `text("hidden4");`, `text(await tools.apply_patch(` + masked},
	} {
		t.Run(name, func(t *testing.T) {
			inner := memsession.New()
			store, err := redact.FromConfig(linestore.Wrap(inner), session.Config{RedactAtCapture: &on})
			must(t, err)
			line := map[string]any{"type": "response_item", "payload": map[string]any{"type": "custom_tool_call", "call_id": "c1", "name": "exec", "input": c.script}}
			raw, err := json.Marshal(line)
			must(t, err)
			must(t, store.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Agent: session.AgentCodex, Cwd: "/repo", Seq: 1, Line: line, Original: string(raw)}}))
			must(t, store.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", AccountID: account, Agent: session.AgentCodex, Cwd: "/repo", SubagentID: "a", Seq: 1, Line: line, Original: string(raw)}))
			stored := map[string]any{}
			for collection, subagent := range map[string]string{"transcript_lines": "", "subagent_lines": "a"} {
				originals, err := store.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: "s1", SubagentID: subagent})
				must(t, err)
				if len(originals) != 1 {
					t.Fatalf("%d originals of %s", len(originals), collection)
				}
				var original map[string]any
				must(t, json.Unmarshal([]byte(originals[0].Original), &original))
				docs, err := inner.Unenriched(ctx, collection, "none", 0) // with the neutral record of a line
				must(t, err)
				if len(docs) != 1 {
					t.Fatalf("%d %s", len(docs), collection)
				}
				parsed := docs[0].Map("line")
				if got := parsed.Map("payload")["input"]; got != c.want {
					t.Errorf("%s: input = %q\nwant %q", collection, got, c.want)
				}
				if got := original["payload"].(map[string]any)["input"]; got != c.want {
					t.Errorf("%s: input of the original = %q\nwant %q", collection, got, c.want)
				}
				// The record names the call, and has no text of it.
				rec, err := json.Marshal(docs[0]["agent_line"])
				must(t, err)
				if !strings.Contains(string(rec), `"script_exec"`) || strings.Contains(string(rec), "Patch") {
					t.Errorf("%s: agent_line = %s", collection, rec)
				}
				full := agentline.OfDoc(docs[0])
				if len(full.Events) != 1 || full.Events[0].Action == nil || full.Events[0].Action.Arguments["input"] != c.want {
					t.Errorf("%s: the record of the masked line = %+v", collection, full)
				}
				activity, err := enrichers.ActivityKind.Enrich(ctx, docs[0], nil)
				must(t, err)
				if a := activity.(enrichers.ActivityKindResult); a.ToolName != "exec" || !strings.HasSuffix(a.Detail, "[PRIVATE]") {
					t.Errorf("%s: activity = %+v", collection, a)
				}
				stored[collection], stored["original of "+collection] = docs[0], originals
				stored["record of "+collection], stored["activity of "+collection] = full, activity
				stored["text of "+collection] = agentline.LineText(full)
			}
			for name, v := range stored {
				raw, err := json.Marshal(session.JSONTimes(v))
				must(t, err)
				if strings.Contains(string(raw), "hidden") || !strings.Contains(string(raw), "shown1") {
					t.Errorf("%s: %s", name, raw)
				}
			}
		})
	}
}

func TestWithoutRedactAtCaptureTheStoreHoldsTheOriginals(t *testing.T) {
	store, err := redact.FromConfig(memsession.New(), session.Config{})
	must(t, err)
	if _, wrapped := store.(*redact.Store); wrapped {
		t.Error("an empty config wrapped the store")
	}
	if stored := capture(t, store, "/repo"); !strings.Contains(stored, secrets[0]) {
		t.Error("the originals are missing without redaction")
	}
}

func TestASessionUnderAnExcludedPathIsNeverStored(t *testing.T) {
	inner := memsession.New()
	store, err := redact.FromConfig(inner, session.Config{ExcludePaths: []string{"/work/secret-*"}})
	must(t, err)
	capture(t, store, "/work/secret-repo/sub")
	ctx := context.Background()
	found, err := inner.FindSessions(ctx, session.SessionQuery{AccountID: account})
	must(t, err)
	events, err := inner.BashEvents(ctx, session.CommandQuery{AccountID: account, PatternRe: "."})
	must(t, err)
	n, err := inner.CountTranscriptLines(ctx, account, "11111111-2222-3333-4444-555555555555")
	must(t, err)
	blobs, err := inner.Blobs(ctx, account, "11111111-2222-3333-4444-555555555555")
	must(t, err)
	subs, err := inner.SubagentIDs(ctx, account, "11111111-2222-3333-4444-555555555555")
	must(t, err)
	if len(found) != 0 || len(events) != 0 || n != 0 || len(blobs) != 0 || len(subs) != 0 {
		t.Errorf("stored for an excluded path: %d sessions, %d events, %d lines, %d blobs, %d subagents", len(found), len(events), n, len(blobs), len(subs))
	}
	// Another path is captured as usual by the same store.
	capture(t, store, "/work/open")
}

// One person's writes can name several accounts: an event the hooks put in
// the write-ahead log names none, and an earlier one names "unknown". Their
// store keeps an excluded session out whatever account a write names; a
// store of many accounts keeps each account's marks apart.
func TestAnExclusionHoldsForEveryAccountOfOnePersonOnly(t *testing.T) {
	ctx := context.Background()
	type testCase struct {
		name    string
		opts    []redact.Option
		want    int
		exclude func(*testing.T, session.Store)
	}
	var cases []testCase
	add := func(how string, exclude func(*testing.T, session.Store)) {
		cases = append(cases, testCase{"one person, " + how, []redact.Option{redact.OnePerson()}, 0, exclude},
			testCase{"many accounts, " + how, nil, 2, exclude})
	}
	add("by the session", func(t *testing.T, st session.Store) {
		must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, Cwd: "/work/secret-repo", LastSeen: time.Now()}))
	})
	for name, write := range lineWriters {
		add("by the folder sent with a line, "+name, func(t *testing.T, st session.Store) {
			must(t, write(st, codexLine(0, "/work/secret-repo", "compacted", nil)))
		})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inner := memsession.New()
			store, err := redact.FromConfig(inner, session.Config{ExcludePaths: []string{"/work/secret-*"}}, c.opts...)
			must(t, err)
			c.exclude(t, store)
			for _, acc := range []string{"unknown", "another"} {
				must(t, store.UpsertBlob(ctx, session.Blob{SessionID: "s1", BlobType: "tool-result", Name: acc, Content: "x", Encoding: "utf8", AccountID: acc}))
			}
			stored := 0
			for _, acc := range []string{"unknown", "another"} {
				blobs, err := inner.Blobs(ctx, acc, "s1")
				must(t, err)
				stored += len(blobs)
			}
			if stored != c.want {
				t.Errorf("%d blobs stored, want %d", stored, c.want)
			}
		})
	}
}

func TestABadPatternIsReportedAndTheRestStillApply(t *testing.T) {
	on := true
	store, err := redact.FromConfig(memsession.New(), session.Config{RedactAtCapture: &on, RedactPatterns: []string{"("}, ExcludePaths: []string{"["}})
	if err == nil || !strings.Contains(err.Error(), "redactPatterns[0]") || !strings.Contains(err.Error(), "excludePaths[0]") {
		t.Fatalf("err = %v", err)
	}
	if stored := capture(t, store, "/repo"); strings.Contains(stored, secrets[0]) {
		t.Error("the built-in rules stopped applying")
	}
}

func TestMetadataOnlyCaptureSendsNoContent(t *testing.T) {
	off := false
	inner := memsession.New()
	store, err := redact.FromConfig(inner, session.Config{CaptureContent: &off})
	must(t, err)
	stored := capture(t, store, "/repo")
	for _, s := range secrets {
		if strings.Contains(stored, s) {
			t.Errorf("metadata-only capture stored %q", s)
		}
	}
	ctx := context.Background()
	sid := "11111111-2222-3333-4444-555555555555"
	n, err := inner.CountTranscriptLines(ctx, account, sid)
	must(t, err)
	blobs, err := inner.Blobs(ctx, account, sid)
	must(t, err)
	subs, err := inner.SubagentIDs(ctx, account, sid)
	must(t, err)
	if n != 0 || len(blobs) != 0 || len(subs) != 0 {
		t.Errorf("metadata-only capture stored %d lines, %d blobs, %d subagents", n, len(blobs), len(subs))
	}
	full, err := inner.FullSession(ctx, account, sid)
	must(t, err)
	events, _ := full["hook_events"].([]session.Doc)
	names := map[string]bool{}
	for _, ev := range events {
		name, _ := ev.String("hook_event_name")
		names[name] = true
		if ev["prompt"] != nil || ev["tool_input"] != nil {
			t.Errorf("%s kept its content: %v", name, ev)
		}
	}
	if !names["SessionStart"] || !names["PreToolUse"] || !names["UserPromptSubmit"] || full["cwd"] != "/repo" {
		t.Errorf("metadata was lost: events %v, session %v", names, full)
	}

	must(t, store.SetSessionMeta(ctx, account, sid, session.Doc{"title": "Rotate " + secrets[0], "title_kind": "ai", "entrypoint": "cli"}))
	must(t, store.SetSessionMeta(ctx, account, sid, session.Doc{"title": "only a title"}))
	link := session.Doc{"0123456789abcdef": session.Doc{"kind": "ticket", "id": "ACME-1"}}
	must(t, store.SetSessionMeta(ctx, account, sid, session.Doc{session.LinksField: link, session.UserLinksField: link}))
	rec, err := inner.GetSession(ctx, account, sid)
	must(t, err)
	if rec["title"] != nil || rec["title_kind"] != nil || rec[session.LinksField] != nil || rec[session.UserLinksField] != nil || rec["entrypoint"] != "cli" {
		t.Errorf("session meta under metadata-only capture = %v", rec)
	}
}

func TestSubagentBatchIsRedactedAndExcludedPerLine(t *testing.T) {
	on := true
	inner := memsession.New()
	store, err := redact.FromConfig(inner, session.Config{RedactAtCapture: &on, ExcludePaths: []string{"/work/secret-*"}})
	must(t, err)
	ctx := context.Background()
	line := func(sid string, seq int, cwd string) session.SubagentLine {
		return session.SubagentLine{SessionID: sid, SubagentID: "agent", Seq: seq, AccountID: account,
			Line: map[string]any{"type": "user", "cwd": cwd, "message": map[string]any{"content": "the key is " + secrets[0]}}}
	}
	must(t, store.UpsertSubagentLines(ctx, []session.SubagentLine{
		line("hidden", 0, "/work/secret-repo"), line("open", 0, "/repo"), line("open", 1, "/repo"),
	}))
	hidden, err := inner.SubagentIDs(ctx, account, "hidden")
	must(t, err)
	if len(hidden) != 0 {
		t.Errorf("stored for an excluded path: %v", hidden)
	}
	subs, err := inner.SubagentLines(ctx, account, "open", "agent")
	must(t, err)
	raw, err := json.Marshal(session.JSONTimes(subs))
	must(t, err)
	if len(subs) != 2 || strings.Contains(string(raw), secrets[0]) || !strings.Contains(string(raw), `"redacted":["`) {
		t.Errorf("batch not redacted line by line: %s", raw)
	}
	must(t, store.UpsertSubagentLines(ctx, []session.SubagentLine{line("hidden", 1, "/repo")}))
	if hidden, _ = inner.SubagentIDs(ctx, account, "hidden"); len(hidden) != 0 {
		t.Errorf("a later line of an excluded session was stored: %v", hidden)
	}
}

// lineWriters are the three ways to write a line.
var lineWriters = map[string]func(session.Store, session.SubagentLine) error{
	"UpsertTranscriptLines": func(s session.Store, l session.SubagentLine) error {
		return s.UpsertTranscriptLines(context.Background(), []session.TranscriptLine{{SessionID: l.SessionID, Seq: l.Seq, Line: l.Line, AccountID: l.AccountID, Agent: l.Agent, Cwd: l.Cwd}})
	},
	"UpsertSubagentLine": func(s session.Store, l session.SubagentLine) error {
		return s.UpsertSubagentLine(context.Background(), l)
	},
	"UpsertSubagentLines": func(s session.Store, l session.SubagentLine) error {
		return s.UpsertSubagentLines(context.Background(), []session.SubagentLine{l})
	},
}

func codexLine(seq int, cwd, typ string, payload map[string]any) session.SubagentLine {
	return session.SubagentLine{SessionID: "s1", SubagentID: "a", Seq: seq, AccountID: account, Agent: session.AgentCodex, Cwd: cwd,
		Line: map[string]any{"type": typ, "payload": payload}}
}

// countLines is how many lines of both kinds the store has.
func countLines(t *testing.T, st session.Store) int {
	t.Helper()
	n := 0
	for _, collection := range []string{"transcript_lines", "subagent_lines"} {
		found, err := st.Unenriched(context.Background(), collection, "none", 0)
		must(t, err)
		n += len(found)
	}
	return n
}

// No hook event names the folder of these sessions, and a store that starts
// anew remembers nothing: each line has to be enough.
func TestExcludedFolderOfACodexLine(t *testing.T) {
	cfg := session.Config{ExcludePaths: []string{"/work/secret-*"}}
	message := map[string]any{"type": "message", "role": "assistant"}
	const secret, open = "/work/secret-repo/sub", "/work/open"
	other := func(agent string, line map[string]any) session.SubagentLine {
		return session.SubagentLine{SessionID: "s1", SubagentID: "a", AccountID: account, Agent: agent, Cwd: open, Line: line}
	}
	inherited := codexLine(1, open, "turn_context", map[string]any{"cwd": secret})
	inherited.Line.(map[string]any)["metadata"] = map[string]any{"inherited_user_message": true}
	for name, write := range lineWriters {
		t.Run(name, func(t *testing.T) {
			inner := memsession.New()
			for instance := range 2 {
				store, err := redact.FromConfig(inner, cfg)
				must(t, err)
				must(t, write(store, codexLine(2*instance, secret, "response_item", message)))
				must(t, write(store, codexLine(2*instance+1, open, "response_item", message)))
			}
			if n := countLines(t, inner); n != 0 {
				t.Errorf("%d lines stored by the folder sent with the line, want 0", n)
			}

			// The folder the line itself names counts too, whatever was sent.
			for i, l := range []session.SubagentLine{
				codexLine(0, open, "session_meta", map[string]any{"id": "s1", "session_id": "s1", "cwd": secret}),
				codexLine(1, open, "turn_context", map[string]any{"cwd": secret, "model": "gpt-a"}),
				// These have a folder that their record leaves out.
				codexLine(1, open, "session_meta", map[string]any{"id": "s0", "cwd": secret}),
				inherited,
				other("gemini", map[string]any{"type": "x", "cwd": secret}),
				other("Codex", map[string]any{"type": "x", "cwd": secret}),
				other("", map[string]any{"type": "x", "cwd": secret}),
				// A folder can be written as an address.
				codexLine(1, "file://"+secret, "response_item", message),
				codexLine(1, "file://localhost/work/secret%2Drepo", "response_item", message),
				codexLine(1, open, "session_meta", map[string]any{"id": "s0", "cwd": "file://" + secret}),
			} {
				inner := memsession.New()
				store, err := redact.FromConfig(inner, cfg)
				must(t, err)
				must(t, write(store, l))
				if n := countLines(t, inner); n != 0 {
					t.Errorf("line %d: %d lines stored of an excluded folder, want 0", i, n)
				}
			}

			store, err := redact.FromConfig(inner, cfg)
			must(t, err)
			must(t, write(store, codexLine(0, "file://"+open, "response_item", message)))
			if n := countLines(t, inner); n != 1 {
				t.Errorf("%d lines stored of an open folder, want 1", n)
			}
		})
	}
}

// A server takes the lines of a relay by the same rule as the relay itself, by
// the folder that is sent with each.
func TestEachWayToNameAnExcludedFolder(t *testing.T) {
	cfg := session.Config{ExcludePaths: []string{"/secret"}}
	for name, write := range lineWriters {
		for what, text := range codextest.SecretLines {
			inner, cwd := memsession.New(), "/w"
			store, err := redact.FromConfig(inner, cfg)
			must(t, err)
			before := 0
			for i, raw := range strings.Split(strings.TrimSpace(text)+"\n"+`{"type":"compacted","payload":{}}`, "\n") {
				before = countLines(t, inner)
				l := codexLine(i, cwd, "", nil)
				must(t, json.Unmarshal([]byte(raw), &l.Line))
				line := session.Doc(l.Line.(map[string]any))
				if dir, _ := line.Map("payload").String("cwd"); line["type"] == "turn_context" {
					l.Cwd, cwd = dir, dir
				}
				must(t, write(store, l))
			}
			if n := countLines(t, inner); n != before || n > 1 {
				t.Errorf("%s, %s: %d lines are stored, the last one after the folder was named", name, what, n)
			}
		}
	}
}

// A line that comes without its folder is taken to be in that of its session.
func TestARelativeFolderOfALineWithoutOne(t *testing.T) {
	for name, write := range lineWriters {
		for _, c := range []struct {
			session, dir string
			want         int
		}{{"/w", "sub", 1}, {"/w", "../secret", 0}, {"/secret", "../w", 1}, {"", "sub", 0}} {
			inner := memsession.New()
			store, err := redact.FromConfig(inner, session.Config{ExcludePaths: []string{"/secret"}})
			must(t, err)
			if c.session != "" {
				must(t, inner.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: account, Cwd: c.session, LastSeen: time.Now()}))
			}
			must(t, write(store, codexLine(0, "", "event_msg", map[string]any{"type": "exec_command_end", "cwd": c.dir})))
			if n := countLines(t, inner); n != c.want {
				t.Errorf("%s: %q of a session in %q: %d lines are stored, want %d", name, c.dir, c.session, n, c.want)
			}
		}
	}
}

// Codex takes ".." from the names, and the system from the folder that a
// symlink stands for. Either can be the excluded one.
func TestExcludedFolderAfterASymlink(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for _, name := range []string{"work", "far/deep", "far/secret", "real"} {
		must(t, os.MkdirAll(filepath.Join(dir, name), 0o700))
	}
	must(t, os.Symlink(filepath.Join(dir, "far/deep"), filepath.Join(dir, "work/link")))
	must(t, os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "work/alias")))
	for path, pattern := range map[string]string{
		"/work/link/../secret": "/far/secret",
		"/work/link/../alias":  "/real",
		"/work/alias":          "/real",
		// The folder itself, or that of the pattern, is gone.
		"/work/alias/gone/sub":      "/real",
		"/work/link/../secret/gone": "/far/secret",
		"/real/gone":                "/work/alias/gone",
	} {
		if !redact.ExcludedFolder([]string{dir + pattern})(dir + path) {
			t.Errorf("%s is not covered by %s", path, pattern)
		}
	}
	if redact.ExcludedFolder([]string{dir + "/far/secret"})(dir + "/work/link") {
		t.Error("an open folder is covered")
	}
}

// One excluded line drops the whole batch of its session, also the lines
// before it.
func TestABatchWithOneExcludedLineIsDroppedWhole(t *testing.T) {
	inner := memsession.New()
	store, err := redact.FromConfig(inner, session.Config{ExcludePaths: []string{"/work/secret-*"}})
	must(t, err)
	ctx := context.Background()
	first, second := codexLine(0, "/work/open", "compacted", nil), codexLine(1, "/work/secret-repo", "compacted", nil)
	other := codexLine(0, "/work/open", "compacted", nil)
	other.SessionID = "s2"
	must(t, store.UpsertSubagentLines(ctx, []session.SubagentLine{first, other, second}))
	ids, err := inner.SubagentIDs(ctx, account, "s1")
	must(t, err)
	if n := countLines(t, inner); n != 1 || len(ids) != 0 {
		t.Errorf("%d lines stored, subagents of the excluded session %v; want the other session's line alone", n, ids)
	}
}

// opaqueAddress is how Codex writes a path that no address can hold
// (utils/path-uri).
func opaqueAddress(path []byte) string {
	return "file:///%00/bad/path/" + base64.RawURLEncoding.EncodeToString(path)
}

func utf16Bytes(s string) []byte {
	var out []byte
	for _, unit := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, unit)
	}
	return out
}

// A folder written as an address is checked as the path it stands for, and
// one that cannot be decoded counts as excluded: nobody can say it is not.
func TestExcludedFolderWrittenAsAnAddress(t *testing.T) {
	globs := session.Config{ExcludePaths: []string{"/work/secret-*", "C:/work/secret-*", "//share/work/secret-*"}}
	const plain = "/work/open"
	message := map[string]any{"type": "message", "role": "assistant"}
	places := map[string]func(address string) session.SubagentLine{
		"sent": func(a string) session.SubagentLine { return codexLine(1, a, "response_item", message) },
		"turn_context": func(a string) session.SubagentLine {
			return codexLine(1, plain, "turn_context", map[string]any{"cwd": a})
		},
		"command": func(a string) session.SubagentLine {
			return codexLine(1, plain, "event_msg", map[string]any{"type": "item_completed", "item": map[string]any{
				"type": "CommandExecution", "id": "exec-1", "command": []any{"ls"}, "cwd": a}})
		},
		"exec_command": func(a string) session.SubagentLine {
			return codexLine(1, plain, "response_item", map[string]any{"type": "function_call", "name": "exec_command", "call_id": "c",
				"arguments": `{"cmd":"ls","workdir":"` + a + `"}`})
		},
		"local_shell": func(a string) session.SubagentLine {
			return codexLine(1, plain, "response_item", map[string]any{"type": "local_shell_call", "call_id": "c",
				"action": map[string]any{"type": "exec", "command": []any{"ls"}, "working_directory": a}})
		},
	}
	for _, tc := range []struct {
		name, address string
		stored        bool // with excludePaths; without, a line always is
	}{
		{"an open folder", "file:///work/open", true},
		{"an open folder, upper case", "FILE:///work/open", true},
		{"an open folder, one slash", "file:/work/open", true},
		{"an open folder, opaque Unix", opaqueAddress([]byte("/work/open\xff")), true},
		{"an open folder, opaque Windows", opaqueAddress(utf16Bytes(`C:\work\open`)), true},
		{"opaque Unix", opaqueAddress([]byte("/work/secret-\xff/sub")), false},
		{"opaque Windows", opaqueAddress(utf16Bytes(`C:\work\secret-repo\sub`)), false},
		{"opaque Windows share", opaqueAddress(utf16Bytes(`\\share\work\secret-repo`)), false},
		{"opaque, upper case", strings.Replace(opaqueAddress([]byte("/work/secret-\xff")), "file", "File", 1), false},
		{"upper case", "FILE:///work/secret-repo", false},
		{"upper case host", "file://LOCALHOST/work/secret-repo", false},
		{"one slash", "file:/work/secret-repo", false},
		{"one slash, escaped", "file:/work/secret%2Drepo", false},
		{"malformed, excluded", "file:///work/secret-repo/a%zz", false},
		{"malformed with localhost, excluded", "file://localhost/work/secret-repo/a%zz", false},
		// Nothing below names an excluded folder that can be read.
		{"malformed", "file:///work/open/a%zz", false},
		{"malformed with localhost", "file://localhost/work/open/a%zz", false},
		{"opaque, no base64", "file:///%00/bad/path/no base64!", false},
		{"opaque, of another kind", "file:///%00/worse/path/L3dvcms", false},
		{"more than a path", "file:///work/open#a", false},
		{"no slash", "file:work", false},
		{"no path", "file://", false},
	} {
		for place, line := range places {
			for name, write := range lineWriters {
				t.Run(tc.name+"/"+place+"/"+name, func(t *testing.T) {
					for _, cfg := range []session.Config{globs, {}} {
						inner := memsession.New()
						store, err := redact.FromConfig(inner, cfg)
						must(t, err)
						must(t, write(store, line(tc.address)))
						want := 0
						if tc.stored || len(cfg.ExcludePaths) == 0 {
							want = 1
						}
						if n := countLines(t, inner); n != want {
							t.Errorf("%d lines stored in %q with excludePaths %q, want %d", n, tc.address, cfg.ExcludePaths, want)
						}
					}
				})
			}
		}
	}
}

// Without excludePaths no address matters, also to the store that masks or
// keeps metadata only.
func TestAnUnreadableAddressWithoutExcludePaths(t *testing.T) {
	on := true
	inner := memsession.New()
	store, err := redact.FromConfig(inner, session.Config{RedactAtCapture: &on})
	must(t, err)
	must(t, store.UpsertSubagentLine(context.Background(), codexLine(0, "file:///%00/bad/path/!", "compacted", nil)))
	if n := countLines(t, inner); n != 1 {
		t.Errorf("%d lines stored, want 1", n)
	}
}

// originals are the texts the store kept of the lines of one write.
func originals(t *testing.T, st session.Store, subagent string) (out []session.OriginalLine) {
	t.Helper()
	out, err := st.OriginalLines(context.Background(), session.OriginalQuery{AccountID: account, SessionID: "s1", SubagentID: subagent})
	must(t, err)
	return out
}

func TestOriginalIsDroppedWhenItDiffers(t *testing.T) {
	line := map[string]any{"type": "response_item", "n": 1, "payload": session.Doc{"text": "the key is " + secrets[2]}}
	masked := `{ "n":1.0, "payload":{"text":"the key is [REDACTED:github-token]"}, "type":"response_item" }`
	text := strings.Replace(masked, "[REDACTED:github-token]", secrets[2], 1)
	for name, c := range map[string]struct {
		text, want string
	}{
		"the text of the line":     {text, masked},
		"another value":            {strings.Replace(text, "1.0", "2", 1), ""},
		"another secret":           {strings.Replace(text, secrets[2], secrets[1], 1), ""},
		"a value less":             {strings.Replace(text, `"n":1.0, `, "", 1), ""},
		"no JSON":                  {"the key is " + secrets[2], ""},
		"a shadowed value, masked": {strings.Replace(text, `"n":1.0`, `"n":"`+secrets[0]+`", "n":1.0`, 1), strings.Replace(masked, `"n":1.0`, `"n":"[REDACTED:api-key]", "n":1.0`, 1)},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			inner := memsession.New()
			on := true
			st, err := redact.FromConfig(inner, session.Config{RedactAtCapture: &on})
			must(t, err)
			want := session.OriginalLine{Original: c.want, OriginalBytes: len(c.text)}
			if c.want == "" {
				want = session.OriginalLine{}
			}
			sub := session.SubagentLine{SessionID: "s1", SubagentID: "one", AccountID: account, Agent: session.AgentCodex, Cwd: "/w", Line: line, Original: c.text}
			must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Agent: session.AgentCodex, Cwd: "/w", Line: line, Original: c.text}}))
			must(t, st.UpsertSubagentLine(ctx, sub))
			sub.SubagentID = "many"
			must(t, st.UpsertSubagentLines(ctx, []session.SubagentLine{sub}))
			for _, subagent := range []string{"", "one", "many"} {
				got := originals(t, inner, subagent)
				if len(got) != 1 || got[0] != want {
					t.Errorf("lines of %q = %+v, want one with %+v", subagent, got, want)
				}
			}
		})
	}
}

// TestCaptureMasksBehindAnEscapeAndInKeys: JSON or program text held in a
// text writes a line break as \n, as the arguments of a Codex call do.
func TestCaptureMasksBehindAnEscapeAndInKeys(t *testing.T) {
	on := true
	secret := "sk-" + "TESTFAKE" + strings.Repeat("0a", 10)
	const mask = "[REDACTED:api-key]"
	arguments := func(secret string) string {
		raw, err := json.Marshal(map[string]any{"cmd": "export A=1\n" + secret + "\n<" + secret, "env": map[string]any{secret: "\t" + secret}})
		must(t, err)
		return string(raw)
	}
	payload := func(secret string) map[string]any {
		return map[string]any{"type": "function_call", "name": "exec_command", "call_id": "c", "arguments": arguments(secret)}
	}
	script := func(secret string) map[string]any {
		return map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": "c", "input": `await tools.exec_command({cmd: "cat <<E\n` + secret + `\nE"})`}
	}
	claude := func(secret string) map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": "t", "name": "T", "input": map[string]any{secret: arguments(secret), "/repo/a.go": "kept\\n"}}}}}
	}
	same := func(what string, got, want any) {
		t.Helper()
		g, err := json.Marshal(got)
		must(t, err)
		w, err := json.Marshal(want)
		must(t, err)
		if string(g) != string(w) {
			t.Errorf("%s:\n got %s\nwant %s", what, g, w)
		}
	}
	ctx := context.Background()

	for name, write := range lineWriters {
		for what, l := range map[string][2]session.SubagentLine{
			"a call":        {codexLine(0, "/repo", "response_item", payload(secret)), codexLine(0, "/repo", "response_item", payload(mask))},
			"a script":      {codexLine(0, "/repo", "response_item", script(secret)), codexLine(0, "/repo", "response_item", script(mask))},
			"a Claude line": {{SessionID: "s1", SubagentID: "a", AccountID: account, Line: claude(secret)}, {Line: claude(mask)}},
		} {
			inner := memsession.New()
			store, err := redact.FromConfig(linestore.Wrap(inner), session.Config{RedactAtCapture: &on})
			must(t, err)
			must(t, write(store, l[0]))
			var docs []session.Doc
			for _, collection := range []string{"transcript_lines", "subagent_lines"} {
				found, err := inner.Unenriched(ctx, collection, "none", 0)
				must(t, err)
				docs = append(docs, found...)
			}
			if len(docs) != 1 {
				t.Fatalf("%s, %s: %d lines stored", name, what, len(docs))
			}
			same(name+", "+what, docs[0]["line"], l[1].Line)
			same(name+", "+what+", redacted", docs[0]["redacted"], []string{"api-key"})
			if raw, err := json.Marshal(session.JSONTimes(docs)); err != nil || strings.Contains(string(raw), secret) {
				t.Errorf("%s, %s: the document holds the credential: %s, %v", name, what, raw, err)
			}
		}
	}

	inner := memsession.New()
	store, err := redact.FromConfig(inner, session.Config{RedactAtCapture: &on})
	must(t, err)
	must(t, store.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": account, "hook_event_name": "PreToolUse",
		"tool_name": "exec_command", "tool_input": map[string]any{secret: arguments(secret), "env": map[string]any{secret: 1.0}}}))
	events, err := inner.Unenriched(ctx, "hook_events", "none", 0)
	must(t, err)
	if len(events) != 1 {
		t.Fatalf("%d hook events stored", len(events))
	}
	same("a hook event", events[0]["tool_input"], map[string]any{mask: arguments(mask), "env": map[string]any{mask: 1.0}})
	same("a hook event, redacted", events[0]["redacted"], []string{"api-key"})

	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	_, err = store.InsertOtelEvents(ctx, []session.OtelEvent{{AccountID: account, SessionID: "s1", Name: "api_error", Timestamp: at,
		Attributes: session.Doc{"error": `{"message":"bad key\n` + secret + `"}`, secret: "v"}}})
	must(t, err)
	otel, err := inner.OtelEvents(ctx, session.OtelQuery{AccountID: account, SessionIDs: []string{"s1"}})
	must(t, err)
	if len(otel) != 1 {
		t.Fatalf("%d OpenTelemetry events stored", len(otel))
	}
	same("attributes", otel[0]["attributes"], map[string]any{"error": `{"message":"bad key\n` + mask + `"}`, mask: "v"})
}

// The model and the live state of an excluded session are not written either.
func TestAnExcludedSessionKeepsItsModelAndState(t *testing.T) {
	ctx, at := context.Background(), time.Now()
	inner := memsession.New()
	must(t, inner.UpsertSession(ctx, session.Session{AccountID: account, SessionID: "s", Cwd: "/work", LastSeen: at}))
	st := &redact.Store{Store: inner, Exclude: redact.Paths{"/secret"}}
	set := func(id, value string) {
		t.Helper()
		if _, _, err := st.SetModel(ctx, account, "s", value, at); err != nil {
			t.Error(err)
		}
		if _, _, err := st.SetModelIfNewest(ctx, account, "s", value+"-late", at.Add(time.Minute)); err != nil {
			t.Error(err)
		}
		if _, _, err := st.SetLiveState(ctx, account, "s", id, "", at.Add(time.Minute)); err != nil {
			t.Error(err)
		}
	}
	set("working", "one")
	before, err := inner.GetSession(ctx, account, "s")
	must(t, err)
	if before["model"] == nil || before["live_state"] == nil {
		t.Fatalf("before: %v", before)
	}
	st.ExcludeSession(account, "s")
	at = at.Add(time.Hour)
	set("waiting", "two")
	after, err := inner.GetSession(ctx, account, "s")
	must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("after = %v, want %v", after, before)
	}
}

// The record that was announced before a hook event excluded its session is
// stored, once and only as it was announced. Every other one is dropped, so a
// server, which nothing announces a record to, drops each.
func TestOnlyTheAnnouncedRecordOfAnExcludedSessionIsStored(t *testing.T) {
	ctx, at := context.Background(), time.Now()
	first := session.Session{AccountID: account, SessionID: "s", Cwd: "/work", TranscriptPath: "/t/s.jsonl", LastSeen: at}
	with := func(change func(*session.Session)) session.Session {
		s := first
		change(&s)
		return s
	}
	withGit := with(func(s *session.Session) { s.GitOrigin, s.GitBranch = "https://github.com/o/r.git", "main" })
	event := func(st *redact.Store, acc, cwd string) {
		t.Helper()
		must(t, st.InsertHookEvent(ctx, session.Doc{"account_id": acc, "session_id": "s", "cwd": cwd}))
	}
	enter := func(st *redact.Store) { event(st, account, "/secret") }
	line := func(st *redact.Store) {
		must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{AccountID: account, SessionID: "s", Line: session.Doc{"cwd": "/secret"}}}))
	}
	for name, c := range map[string]struct {
		before   func(*redact.Store)
		announce session.Session
		after    func(*redact.Store)
		upsert   session.Session
		stored   bool
	}{
		"announced":                  {nil, first, enter, withGit, true},
		"after more events":          {nil, first, func(st *redact.Store) { enter(st); event(st, account, "/work"); enter(st) }, withGit, true},
		"not announced":              {nil, session.Session{}, enter, withGit, false},
		"announced by another":       {nil, with(func(s *session.Session) { s.AccountID = "another" }), enter, withGit, false},
		"excluded before":            {enter, first, nil, withGit, false},
		"announced from the folder":  {nil, with(func(s *session.Session) { s.Cwd = "/secret/x" }), nil, withGit, false},
		"a project in the folder":    {nil, with(func(s *session.Session) { s.ProjectPath = "/secret" }), nil, withGit, false},
		"announced without a folder": {nil, with(func(s *session.Session) { s.Cwd = "" }), enter, with(func(s *session.Session) { s.Cwd = "" }), false},
		"of a later event":           {nil, first, enter, with(func(s *session.Session) { s.LastSeen = at.Add(time.Second) }), false},
		"with another folder":        {nil, first, enter, with(func(s *session.Session) { s.Cwd = "/other" }), false},
		"of Codex":                   {nil, with(func(s *session.Session) { s.Agent = session.AgentCodex }), enter, with(func(s *session.Session) { s.Agent = session.AgentCodex }), false},
		"excluded by its files":      {nil, first, func(st *redact.Store) { enter(st); st.ExcludeSession(account, "s") }, withGit, false},
		"excluded by a line":         {nil, first, line, withGit, false},
	} {
		t.Run(name, func(t *testing.T) {
			inner := memsession.New()
			st := &redact.Store{Store: inner, Exclude: redact.Paths{"/secret"}}
			if c.before != nil {
				c.before(st)
			}
			if c.announce.SessionID != "" {
				st.AnnounceSession(c.announce)
			}
			if c.after != nil {
				c.after(st)
			}
			must(t, st.UpsertSession(ctx, c.upsert))
			doc, err := inner.GetSession(ctx, account, "s")
			if stored := err == nil; stored != c.stored {
				t.Fatalf("record = %v, want one: %v", doc, c.stored)
			}
			if !c.stored {
				return
			}
			must(t, inner.TouchSession(ctx, account, "s", at.Add(time.Minute)))
			must(t, st.UpsertSession(ctx, c.upsert))
			if doc, _ := inner.GetSession(ctx, account, "s"); doc["last_seen"].(time.Time).Equal(at) {
				t.Error("the record is stored a second time")
			}
		})
	}
}

// A store without a LinkRule masks a link as any other field: its key stays.
// The stores that clued builds have one (links.MaskStored and its tests).
func TestLinksAreMaskedButKeepTheirKeys(t *testing.T) {
	inner, on := memsession.New(), true
	store, err := redact.FromConfig(inner, session.Config{RedactAtCapture: &on})
	must(t, err)
	ctx := context.Background()
	must(t, store.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, Cwd: "/repo"}))
	found := links.Link{Kind: links.KindLink, URL: "https://wiki.acme.com/x?token=" + secrets[0], Title: "Rotate " + secrets[0]}
	fields := links.Fields([]links.Link{found, {Kind: links.KindTicket, ID: "ACME-1"}}, time.Now())
	must(t, store.SetSessionMeta(ctx, account, "s1", fields))
	rec, err := inner.GetSession(ctx, account, "s1")
	must(t, err)
	stored := rec.Map(session.LinksField)
	if len(stored) != 2 || stored[found.Key()] == nil {
		t.Errorf("keys changed: %v", stored)
	}
	if strings.Contains(fmt.Sprint(stored), secrets[0]) {
		t.Errorf("the secret is stored: %v", stored)
	}
}

// For finds the masking of an account in a store that masks all alike and in
// one that masks by account, also behind a wrapper.
func TestForAnswersForTheAccount(t *testing.T) {
	masks, _ := redact.New(nil)
	inner := memsession.New()
	byAccount := &sessiontest.MaskedByAccount{Store: inner, Masks: map[string]*redact.Redactor{account: masks}}
	for name, c := range map[string]struct {
		store       session.Store
		mine, other *redact.Redactor
	}{
		"none":            {nil, nil, nil},
		"no masking":      {inner, nil, nil},
		"one for all":     {redact.Wrap(inner, masks, nil), masks, masks},
		"folders only":    {redact.Wrap(inner, nil, redact.Paths{"/secret"}), nil, nil},
		"by account":      {byAccount, masks, nil},
		"behind wrappers": {agentstore.Wrap(byAccount, adapters.Default()), masks, nil},
	} {
		for id, want := range map[string]*redact.Redactor{account: c.mine, "other": c.other} {
			if got := redact.For(context.Background(), c.store, id); got != want {
				t.Errorf("%s, %s: %p, want %p", name, id, got, want)
			}
		}
	}
}
