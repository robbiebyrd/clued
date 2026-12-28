package memory

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/summary"
)

// echo is an engine that answers with the whole of what it was asked, so what
// is stored shows what is kept of it.
type echo struct{ prompts *[]string }

func (echo) Name() string { return "echo" }
func (e echo) Run(_ context.Context, prompt, _ string) (string, float64, error) {
	*e.prompts = append(*e.prompts, prompt)
	return prompt, 0, nil
}

// The patch of an edit whose removed line closes the span that the added lines
// are in, as each agent writes it: what holds "hidden" is private.
const (
	privatePatch = "*** Begin Patch\n*** Update File: a.txt\n@@\n shown1\n <private>\n-hidden1</private>\n+hidden2\n+hidden3\n*** End Patch"
	privateDiff  = "@@ -1,3 +1,4 @@\n shown1\n <private>\n-hidden1</private>\n+hidden2\n+hidden3\n"
)

type recorded struct {
	agent string
	lines []string // of the transcript
	shown string   // what memory still says of it
}

func jsonText(t *testing.T, v any) string {
	t.Helper()
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // a tag is written as it is
	must(t, enc.Encode(v))
	return strings.TrimSuffix(b.String(), "\n")
}

// claudeCall and claudeResult are lines of Claude Code, codexCall and codexEvent
// of Codex.
func claudeCall(t *testing.T, tool string, input any) string {
	return jsonText(t, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
		map[string]any{"type": "tool_use", "id": "t1", "name": tool, "input": input}}}})
}

func claudeResult(t *testing.T, result any, content any, isError bool) string {
	return jsonText(t, map[string]any{"type": "user", "toolUseResult": result, "message": map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": content, "is_error": isError}}}})
}

func codexCall(t *testing.T, name, input string) string {
	return jsonText(t, map[string]any{"type": "response_item", "payload": map[string]any{"type": "custom_tool_call", "call_id": "c1", "name": name, "input": input}})
}

func codexFunction(t *testing.T, name string, arguments any) string {
	return jsonText(t, map[string]any{"type": "response_item", "payload": map[string]any{"type": "function_call", "call_id": "c1", "name": name, "arguments": jsonText(t, arguments)}})
}

// escaped is a line whose string of arguments, JSON itself, spells < and > as
// Go's encoder does; the line as JSON then has the backslash twice.
func escaped(line string) string {
	return strings.NewReplacer("<", `\\u003c`, ">", `\\u003e`).Replace(line)
}

func codexEvent(t *testing.T, payload any) string {
	return jsonText(t, map[string]any{"type": "event_msg", "payload": payload})
}

// recordedForms are the forms in which an edit and other private texts are
// recorded with redactAtCapture off.
func recordedForms(t *testing.T) map[string]recorded {
	const claude, codex = session.AgentClaudeCode, session.AgentCodex
	const before, after = "shown1\n<private>\nhidden1</private>\n", "shown1\n<private>\nhidden2\nhidden3\n"
	patch := []any{map[string]any{"oldStart": 1, "oldLines": 3, "newStart": 1, "newLines": 4, "lines": []any{" shown1", " <private>", "-hidden1</private>", "+hidden2", "+hidden3"}}}
	changes := map[string]any{"/r/a.txt": map[string]any{"type": "update", "unified_diff": privateDiff, "move_path": nil}}
	quoted := jsonText(t, privatePatch)
	return map[string]recorded{
		"Edit":            {claude, []string{claudeCall(t, "Edit", map[string]any{"file_path": "/r/a.txt", "old_string": before, "new_string": after})}, "a.txt"},
		"Write":           {claude, []string{claudeCall(t, "Write", map[string]any{"file_path": "/r/a.txt", "content": after})}, "a.txt"},
		"MultiEdit":       {claude, []string{claudeCall(t, "MultiEdit", map[string]any{"file_path": "/r/a.txt", "edits": []any{map[string]any{"old_string": before, "new_string": after}}})}, "a.txt"},
		"structuredPatch": {claude, []string{claudeResult(t, map[string]any{"filePath": "/r/a.txt", "oldString": before, "newString": after, "structuredPatch": patch}, "done", false)}, "a.txt"},
		"an edit that failed": {claude, []string{claudeCall(t, "Edit", map[string]any{"file_path": "/r/a.txt", "old_string": before, "new_string": after}),
			claudeResult(t, "Error: String to replace not found in file.\nString: "+before, "String to replace not found in file.\nString: "+before, true)}, "not found in file"},

		"unified_diff, item":         {codex, []string{codexEvent(t, map[string]any{"type": "item_completed", "item": map[string]any{"type": "FileChange", "id": "exec-1", "status": "completed", "stdout": "Success.", "changes": changes}})}, "a.txt"},
		"unified_diff, legacy":       {codex, []string{codexEvent(t, map[string]any{"type": "patch_apply_end", "call_id": "exec-1", "stdout": "Success.", "success": true, "status": "completed", "changes": changes})}, "a.txt"},
		"apply_patch":                {codex, []string{codexCall(t, "apply_patch", privatePatch)}, "a.txt"},
		"apply_patch, not a patch":   {codex, []string{codexCall(t, "apply_patch", strings.TrimPrefix(privatePatch, "*** Begin Patch\n"))}, ""},
		"exec script, a constant":    {codex, []string{codexCall(t, "exec", `const patch = `+quoted+`; text(await tools.apply_patch(patch)); text("hidden4");`)}, "const patch"},
		"exec script, in the call":   {codex, []string{codexCall(t, "exec", `text(await tools.apply_patch(`+quoted+`)); text("hidden4");`)}, "tools.apply_patch("},
		"exec script, real newlines": {codex, []string{codexCall(t, "exec", "const patch = `"+privatePatch+"`; text(\"hidden4\");")}, "const patch"},
		"exec script that failed": {codex, []string{codexCall(t, "exec", `apply(`+quoted+`)`),
			jsonText(t, map[string]any{"type": "response_item", "payload": map[string]any{"type": "custom_tool_call_output", "call_id": "c1", "output": "Script failed\nWall time 0.1 seconds\nOutput:\nno such file"}})}, "apply("},
		"a shell command, in a list":       {codex, []string{codexFunction(t, "shell", map[string]any{"command": []string{"bash", "-lc", "echo shown1 <private>hidden1</private>; echo shown2"}})}, "shown2"},
		"a shell command, open span":       {codex, []string{codexFunction(t, "exec_command", map[string]any{"cmd": "echo shown1 <private>hidden1"})}, ""},
		"exec script, closed spans":        {codex, []string{codexCall(t, "exec", `text("shown1"); /* <private>hidden1</private> */ text("hidden2");`)}, "shown1"},
		"commit message in a span":         {claude, []string{claudeCall(t, "Bash", map[string]any{"command": "echo shown1; # <private>\ngit commit -m \"hidden1\"\n# </private>\necho shown2"})}, "shown2"},
		"escaped tags in a commit message": {codex, []string{escaped(codexFunction(t, "exec_command", map[string]any{"cmd": `git commit -m "<private>hidden1</private>"`}))}, "exec_command"},
		"escaped tags around a commit":     {codex, []string{escaped(codexFunction(t, "exec_command", map[string]any{"cmd": "echo '<private>'\ngit commit -m hidden1\necho '</private>'"}))}, "exec_command"},
		"exec script, escaped tags":        {codex, []string{codexCall(t, "exec", `text(await tools.apply_patch(`+strings.NewReplacer("<", `\u003c`, ">", `\u003e`).Replace(quoted)+`)); text("hidden4");`)}, "exec"},
		"exec script, escaped opening tag": {codex, []string{codexCall(t, "exec", `text(await tools.apply_patch(`+strings.Replace(quoted, "<private>", `\x3Cprivate\x3E`, 1)+`)); text("hidden4");`)}, "exec"},
		"exec script, an escape and a tag": {codex, []string{codexCall(t, "exec", `text(await tools.apply_patch(`+strings.Replace(quoted, "<private>", `\u003cprivate>`, 1)+`)); /* <private>hidden4</private> */`)}, "exec"},
		"an escape in a prompt":            {claude, []string{jsonText(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": `write \u003cprivate\u003e there`}})}, "write"},
		"an escape in the text of an edit": {claude, []string{claudeCall(t, "Edit", map[string]any{"file_path": "/r/a.txt", "old_string": `\u003cprivate\u003e`, "new_string": "b"})}, "a.txt"},
		"file name in a span":              {claude, []string{claudeCall(t, "Read", map[string]any{"file_path": "/r/<private>client/hidden1.txt"})}, ""},
		"file name of a Codex change":      {codex, []string{codexEvent(t, map[string]any{"type": "item_completed", "item": map[string]any{"type": "FileChange", "id": "exec-1", "status": "completed", "changes": map[string]any{"/r/<private>client/hidden1.txt": map[string]any{"type": "add", "content": "shown"}}}})}, ""},
		"a span in a prompt":               {claude, []string{jsonText(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "shown1 <private>hidden1</private> shown2"}})}, "shown2"},
		"an open span in a reply":          {codex, []string{jsonText(t, map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "shown1 <private>hidden1"}}}})}, "shown1"},
	}
}

// seedRecorded stores a session of the lines between two prompts, as capture
// does with redactAtCapture set or not.
func seedRecorded(t *testing.T, r recorded, title string, masked bool) session.Store {
	t.Helper()
	prompt := func(text string) string {
		if r.agent == session.AgentCodex {
			return jsonText(t, map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": text}}}})
		}
		return jsonText(t, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
	}
	inner := memsession.New()
	st, err := redact.FromConfig(linestore.Wrap(inner), session.Config{RedactAtCapture: &masked})
	must(t, err)
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, ProjectPath: "/r", Agent: r.agent, LastSeen: day1}))
	if title != "" {
		must(t, st.SetSessionMeta(ctx, account, "s1", session.Doc{"title": title}))
	}
	var batch []session.TranscriptLine
	for i, text := range append(append([]string{prompt("first prompt")}, r.lines...), prompt("second prompt")) {
		var line map[string]any
		must(t, json.Unmarshal([]byte(text), &line))
		line["timestamp"] = day1.Format("2006-01-02T15:04:05Z")
		batch = append(batch, session.TranscriptLine{SessionID: "s1", AccountID: account, Agent: r.agent, Seq: 3 * i, Line: line}) // a transcript can have gaps
	}
	must(t, st.UpsertTranscriptLines(ctx, batch))
	must(t, enrich.Pass(ctx, inner, []session.Enricher{enrichers.ActivityKind, enrichers.ErrorFlag, enrichers.ToolResultDetailEnricher}, slog.New(slog.DiscardHandler)))
	return inner
}

// memoryTexts are the texts that memory makes of the session: what an engine is
// asked, and what is stored, by what they are for.
func memoryTexts(t *testing.T, st session.Store) map[string]string {
	t.Helper()
	return memoryTextsMasked(t, st, nil)
}

// memoryTextsMasked is memoryTexts with the redactor r, nil for the built-in
// rules.
func memoryTextsMasked(t *testing.T, st session.Store, r *redact.Redactor) map[string]string {
	t.Helper()
	texts := map[string]string{}
	stored := func(kind string) string {
		events, err := st.MemoryEvents(ctx, session.MemoryQuery{AccountID: account, Kinds: []string{kind}, IncludePrivate: true})
		must(t, err)
		if len(events) != 1 {
			t.Fatalf("%d records of kind %s", len(events), kind)
		}
		return jsonText(t, session.JSONTimes(events[0]))
	}
	svc := newService(st, &clock{t: day1.AddDate(0, 0, 1)})
	svc.Redact, svc.Summary.Redact = r, r
	var prompts []string
	must(t, svc.Checkpoint(ctx, "s1", echo{&prompts}, ""))
	texts["checkpoint, prompt"], texts["checkpoint, stored"] = prompts[0], stored(KindCheckpoint)
	prompts = nil
	_, err := svc.RunSession(ctx, "s1", echo{&prompts}, "")
	must(t, err)
	texts["session note, prompt"], texts["session note, stored"] = prompts[0], stored(KindSession)
	texts["roll-ups, prompts"], texts["day, stored"], texts["recent, stored"] = strings.Join(prompts[1:], "\n"), stored(KindDay), stored(KindRecent)

	_, err = (&summary.Service{Store: st, AccountID: account, Redact: r}).Checkpoint(ctx, "s1", summary.ExtractEngine{}, "")
	must(t, err)
	texts["extract note, stored"] = stored(KindCheckpoint)

	prompts = nil
	p, err := digest.Day(day1.Format("2006-01-02"))
	must(t, err)
	digests := &digest.Service{Store: st, AccountID: account, Query: &query.Service{Store: st, AccountID: account}, Redact: r}
	opts := digest.Options{Kinds: append([]string{"read", "commit", "tool", "result", "other"}, digest.DefaultKinds...)}
	_, err = digests.Generate(ctx, p, opts, echo{&prompts}, "", true)
	must(t, err)
	texts["digest, prompt"], texts["digest, stored"] = prompts[0], stored(digest.Kind)
	return texts
}

// TestNoPrivateLineOfAnEditReachesMemory: with redactAtCapture off the records
// hold everything, and nothing private gets from them to an engine or into a
// record of memory.
func TestNoPrivateLineOfAnEditReachesMemory(t *testing.T) {
	for name, r := range recordedForms(t) {
		t.Run(name, func(t *testing.T) {
			for of, text := range memoryTexts(t, seedRecorded(t, r, "", false)) {
				if strings.Contains(text, "hidden") || strings.Contains(text, "private>") {
					t.Errorf("LEAK %s: %s", of, text)
				}
				if !strings.Contains(text, r.shown) && of != "extract note, stored" {
					t.Errorf("%s: no %q in %s", of, r.shown, text)
				}
			}
		})
	}
}

// TestMemoryOfAMaskedRecordIsAsItWas: what capture masked has no tag left, and
// memory takes its marks as they are.
func TestMemoryOfAMaskedRecordIsAsItWas(t *testing.T) {
	for name, want := range map[string]string{
		"exec script, a constant": "] tool exec: const patch = \"*** Begin Patch\\n*** Update File: a.txt\\n@@\\n shown1\\n [PRIVATE]\n",
		"a span in a prompt":      "] user: shown1 [PRIVATE] shown2\n",
		"file name in a span":     "] read Read: [PRIVATE]\n",
	} {
		texts := memoryTexts(t, seedRecorded(t, recordedForms(t)[name], "", true))
		if got := texts["session note, prompt"]; !strings.Contains(got, want) {
			t.Errorf("%s: no %q in %s", name, want, got)
		}
		for of, text := range texts {
			if strings.Contains(text, "hidden") {
				t.Errorf("%s, %s: %s", name, of, text)
			}
		}
	}
}

// TestPrivateTitleOfASession: the title is no line, and gets into the prompts
// and the record of a note as well.
func TestPrivateTitleOfASession(t *testing.T) {
	r := recordedForms(t)["Edit"]
	for of, text := range memoryTexts(t, seedRecorded(t, r, "shown <private>hidden</private> title", false)) {
		if strings.Contains(text, "hidden") {
			t.Errorf("%s: %s", of, text)
		}
	}
}

// TestPatchInAnyOtherTextIsOneText pins what the guide says is not covered: in
// a shell command the closing tag of a removed line ends the span.
func TestPatchInAnyOtherTextIsOneText(t *testing.T) {
	r := recorded{session.AgentCodex, []string{codexFunction(t, "exec_command", map[string]any{"cmd": "apply_patch <<'EOF'\n" + privatePatch + "\nEOF"})}, ""}
	text := memoryTexts(t, seedRecorded(t, r, "", false))["session note, prompt"]
	if strings.Contains(text, "hidden1") || !strings.Contains(text, "+hidden2") {
		t.Errorf("prompt = %s", text)
	}
}

// TestRowsOfPrivateRecords is what the timeline of a note says of each form.
func TestRowsOfPrivateRecords(t *testing.T) {
	const patch = `*** Begin Patch\n*** Update File: a.txt\n@@\n shown1\n`
	for name, want := range map[string]string{
		"Edit":                             "edit Edit: a.txt",
		"structuredPatch":                  "result: a.txt L1-4 +2 -1",
		"unified_diff, item":               "edit apply_patch: a.txt",
		"apply_patch":                      "edit apply_patch: a.txt",
		"exec script, a constant":          `tool exec: const patch = "` + patch,
		"exec script, closed spans":        `tool exec: text("shown1"); /*`,
		"commit message in a span":         "bash Bash: echo shown1; # echo shown2",
		"a span in a prompt":               "user: shown1 shown2",
		"escaped tags in a commit message": `commit exec_command: git commit -m ""`,
		"exec script, escaped tags":        `tool exec: text(await tools.apply_patch("` + patch,
		"an escape in a prompt":            "user: write",
		"an escape in the text of an edit": "edit Edit: a.txt",
		"an open span in a reply":          "response: shown1",
		"a shell command, in a list":       "bash shell: echo shown1 ; echo shown2",
		"a shell command, open span":       "bash exec_command: ",
		"file name in a span":              "read Read: .", // of a name nothing is left of
		"file name of a Codex change":      "edit apply_patch: .",
	} {
		prompt := memoryTexts(t, seedRecorded(t, recordedForms(t)[name], "", false))["session note, prompt"]
		if row := "[09:00] " + want + "\n"; !strings.Contains(prompt, row) {
			t.Errorf("%s: no %q in %s", name, row, prompt)
		}
	}
}
