package codex_test

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/tail"
)

// These tests read whole rollouts as a later reader of the records will.

func recordsOf(t testing.TB, rollout string) []record.Record {
	t.Helper()
	var out []record.Record
	for _, l := range recorded(t, rollout) {
		out = append(out, codex.Decode(l.seq, l.line))
	}
	return out
}

// steps and actions are the events of the records, in order.
func steps(records []record.Record) (out []record.Step) {
	for _, r := range records {
		for _, e := range r.Events {
			if e.Step != nil {
				out = append(out, *e.Step)
			}
		}
	}
	return out
}

func actions(records []record.Record) (out []record.Action) {
	for _, r := range records {
		for _, e := range r.Events {
			if e.Action != nil {
				out = append(out, *e.Action)
			}
		}
	}
	return out
}

// folded joins what the records say of each call: a later event adds to an
// earlier one of the same id, and of a command to what is known of it.
func folded(records []record.Record) map[string]record.Action {
	out := map[string]record.Action{}
	for _, a := range actions(records) {
		all, known := out[a.ActionID]
		if !known {
			out[a.ActionID] = a
			continue
		}
		if a.Name != "" {
			all.Name, all.Arguments = a.Name, a.Arguments
		}
		if a.Output != nil {
			all.Output, all.Extensions = a.Output, a.Extensions
		}
		all.Errored = all.Errored || a.Errored
		if a.Error != nil {
			all.Error = a.Error
		}
		switch {
		case all.Canonical == nil:
			all.Canonical = a.Canonical
		case a.Canonical != nil && a.Canonical.ShellCommand != nil && all.Canonical.ShellCommand != nil:
			command := *all.Canonical.ShellCommand
			if c := a.Canonical.ShellCommand; c.Command != "" {
				command.Command, command.Cwd = c.Command, c.Cwd
			}
			if code := a.Canonical.ShellCommand.ExitCode; code != nil {
				command.ExitCode = code
			}
			all.Canonical = &record.Canonical{Type: record.KindShellCommand, ShellCommand: &command}
		case a.Canonical != nil && a.Canonical.Subagent != nil && a.Canonical.Subagent.TrajectoryID != "",
			a.Canonical != nil && a.Canonical.FileRead != nil:
			all.Canonical = a.Canonical
		}
		out[a.ActionID] = all
	}
	return out
}

// said are the texts of the steps shown as the role's.
func said(records []record.Record, role string) []string {
	var out []string
	for _, s := range steps(records) {
		if text := s.Text(); s.ShownRole() == role && text != "" {
			out = append(out, text)
		}
	}
	return out
}

// copies are the texts of the items of a rollout that repeat what the user
// or the agent said, which gives a second opinion on the messages. The
// legacy mode has the event instead.
func copies(t testing.TB, rollout, item, part, event string) []string {
	t.Helper()
	var out []string
	for _, l := range recorded(t, rollout) {
		payload := value.Object(value.Object(l.line)["payload"])
		if text := value.Str(payload, "message"); strings.HasPrefix(rollout, "t-legacy") && value.Str(payload, "type") == event {
			out = append(out, text)
		}
		it := value.Object(payload["item"])
		if value.Str(it, "type") != item {
			continue
		}
		for _, c := range value.List(it["content"]) {
			if text := value.Str(value.Object(c), "text"); value.Str(value.Object(c), "type") == part {
				out = append(out, text)
			}
		}
	}
	return out
}

// TestTheConversation compares who said what with Codex's own items: what it
// added to a message is never shown as the user's.
func TestTheConversation(t *testing.T) {
	for name := range rollouts {
		records := recordsOf(t, name)
		if got, want := said(records, "user"), copies(t, name, "UserMessage", "text", "user_message"); !slices.Equal(got, want) {
			t.Errorf("%s: the user said %q, want %q", name, got, want)
		}
		got, want := said(records, record.RoleAssistant), copies(t, name, "AgentMessage", "Text", "agent_message")
		if !slices.Equal(got, want) {
			t.Errorf("%s: the agent said %q, want %q", name, got, want)
		}
		// One was stopped before a reply, the others got none from the API.
		if silent := name == "h-interrupt" || strings.HasPrefix(name, "l-api-error"); (len(want) == 0) != silent {
			t.Errorf("%s has %d replies", name, len(want))
		}
		for _, s := range steps(records) {
			if in := s.Extensions.Facts().Injected; in != nil && s.ShownRole() == "user" {
				t.Errorf("%s: injected text %v is shown as the user's", name, in.Kinds)
			}
		}
	}
}

// TestReasoningOfTheRecordings compares the summaries with Codex's copies of
// them: an item, or in the legacy mode an event for each part.
func TestReasoningOfTheRecordings(t *testing.T) {
	n := map[string]int{}
	for name := range rollouts {
		var got, want []string
		for _, s := range steps(recordsOf(t, name)) {
			for _, p := range s.Content {
				if p.Reasoning == nil {
					continue
				}
				if got = append(got, p.Reasoning.Text); !p.Reasoning.Summarized {
					t.Errorf("%s: %q is no summary", name, p.Reasoning.Text)
				}
			}
		}
		for _, l := range recorded(t, name) {
			payload := value.Object(value.Object(l.line)["payload"])
			if value.Str(payload, "type") == "agent_reasoning" {
				want = append(want, value.Str(payload, "text"))
			}
			for _, text := range value.List(value.Object(payload["item"])["summary_text"]) {
				want = append(want, text.(string))
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: the reasoning is %q, want %q", name, got, want)
		}
		if len(got) > 0 {
			n[name] = len(got)
		}
	}
	if n["j-reasoning"] != 9 || n["t-legacy-direct"] == 0 {
		t.Errorf("the summaries of the recordings: %v", n)
	}
}

func user(texts ...string) session.Doc {
	var content []any
	for _, text := range texts {
		part := session.Doc{"type": "input_text", "text": text}
		if text == "a picture" || text == "a sound" {
			part = session.Doc{"type": map[string]string{"a picture": "input_image", "a sound": "input_audio"}[text], "file_id": "f"}
		}
		content = append(content, part)
	}
	return session.Doc{"type": "message", "role": "user", "content": content}
}

// TestMarkersOfOlderVersions has for each text Codex adds to a message an
// example as its source writes it. None is shown as the user's.
func TestMarkersOfOlderVersions(t *testing.T) {
	for text, kind := range map[string]string{
		"# AGENTS.md instructions for /work\n\n<INSTRUCTIONS>\nUse tabs.\n</INSTRUCTIONS>":                          "agents_md.instructions",
		"<user_instructions>\n\nUse tabs.\n\n</user_instructions>":                                                  "agents_md.instructions",
		"<environment_context>\n  <cwd>/work</cwd>\n</environment_context>":                                         "environments.environment_context",
		"<agent_message_board_notification>\none\n</agent_message_board_notification>":                              "agent_message_board.notification",
		"<skill>\n<name>go</name>\n</skill>":                                                                        "skills.instructions",
		"<user_shell_command>\n<command>\nls\n</command>\n</user_shell_command>":                                    "shell.user_command",
		"<turn_aborted>\nstopped\n</turn_aborted>":                                                                  "generic.turn_aborted",
		"<subagent_notification>\n{}\n</subagent_notification>":                                                     "multi_agent.subagent_notification",
		"<codex_internal_context source=\"goal\">\nGo on.\n</codex_internal_context>":                               "internal_context",
		"<goal_context>\nGo on.\n</goal_context>":                                                                   "goal.internal_context",
		"<recommended_plugins>\none\n</recommended_plugins>":                                                        "plugins.recommendations",
		"<hook_prompt hook_run_id=\"1\">Go on.</hook_prompt>":                                                       "hooks.prompt",
		"<external_editor>a.go is open</external_editor>":                                                           "additional_context",
		"Warning: The maximum number of unified exec processes you can keep open is 60 and you have 61.":            "generic.warning",
		"Warning: apply_patch was requested via exec_command. Use the apply_patch tool instead of exec_command.":    "generic.warning",
		"Warning: Your account was flagged for potentially high-risk cyber activity and this request was rerouted.": "generic.warning",
	} {
		s := decodeAll("response_item", user(text))[0].Events[0].Step
		if in := s.Extensions.Facts().Injected; s.ShownRole() != record.SourceSystem || in == nil || !slices.Equal(in.Kinds, []string{kind}) {
			t.Errorf("%q is %s, want the kind %s", text, jsonText(t, s), kind)
		}
		// In the middle of a prompt it is the person's.
		if s := decodeAll("response_item", user("Look: "+text))[0].Events[0].Step; s.ShownRole() != "user" {
			t.Errorf("a prompt with %q is shown as the %s's", text, s.ShownRole())
		}
	}
}

// TestUnclosedMarker: a prompt that only begins like a marked text is a prompt.
func TestUnclosedMarker(t *testing.T) {
	for _, text := range []string{"<external_editor> is broken", "<external_a>x</external_b>", "</external_a>"} {
		if s := decodeAll("response_item", user(text))[0].Events[0].Step; s.ShownRole() != "user" {
			t.Errorf("%q is shown as the %s's", text, s.ShownRole())
		}
	}
}

// TestPartsOfAPerson: the notes in the place of a picture or sound are the
// person's, and a kind that occurs twice is named once.
func TestPartsOfAPerson(t *testing.T) {
	message := func(kinds ...any) record.Step {
		m := user(slices.Repeat([]string{"a text"}, len(kinds))...)
		m["internal_chat_message_metadata_passthrough"] = session.Doc{"content_item_kinds": kinds}
		return *decodeAll("response_item", m)[0].Events[0].Step
	}
	for _, kind := range []string{"user.text", "images.preparation_error", "images.unsupported", "images.unavailable", "audio.unsupported"} {
		if s := message(kind); s.ShownRole() != "user" {
			t.Errorf("%s is shown as the %s's", kind, s.ShownRole())
		}
	}
	s := message("skills.instructions", "skills.instructions", "user.goal")
	if got := s.Extensions.Facts().Injected.Kinds; s.ShownRole() != "system" || !slices.Equal(got, []string{"skills.instructions", "user.goal"}) {
		t.Errorf("shown as the %s's with the kinds %q", s.ShownRole(), got)
	}
}

// TestLabelsOfMedia: only the tags Codex puts around a picture or a sound
// are left out, not a prompt that looks like one.
func TestLabelsOfMedia(t *testing.T) {
	for _, tc := range []struct {
		parts []string
		want  string
	}{
		{[]string{"<image>", "a picture", "</image>", "Why?"}, "Why?"},
		{[]string{"<image name=[Image #1] path=\"/a.png\">", "a picture", "</image>", "Why?"}, "Why?"},
		{[]string{"<audio name=[Audio #1] path=\"/a.wav\">", "a sound", "</audio>", "Why?"}, "Why?"},
		{[]string{"<image is broken>", "a picture"}, "<image is broken>"},
		{[]string{"<images look odd> fix <b>", "a picture"}, "<images look odd> fix <b>"},
		{[]string{"<image>", "Why?"}, "<image>\nWhy?"},
		{[]string{"<audio>", "a picture", "</audio>"}, "<audio>\n</audio>"},
	} {
		if got := decodeAll("response_item", user(tc.parts...))[0].Events[0].Step.Text(); got != tc.want {
			t.Errorf("%q is the prompt %q, want %q", tc.parts, got, tc.want)
		}
	}
}

// TestLabelsOfUnreadableMedia: the tags stay around the note that stands in
// the place of a picture or sound. They are left out, the note is kept and
// marked, and tags around any other text are the person's.
func TestLabelsOfUnreadableMedia(t *testing.T) {
	const open, words = "<image name=[Image #1] path=\"/a.png\">", "Why?"
	for _, tc := range []struct {
		parts, kinds []string
		want         []string
		notes        []int
	}{
		{[]string{open, "no picture", "</image>", words}, []string{"user.text", "images.preparation_error", "user.text", "user.text"}, []string{"no picture", words}, []int{0}},
		{[]string{words, "<image>", "no picture", "</image>"}, []string{"user.text", "user.text", "images.unsupported", "user.text"}, []string{words, "no picture"}, []int{1}},
		{[]string{"<audio>", "no sound", "</audio>", words}, []string{"user.text", "audio.unsupported", "user.text", "user.text"}, []string{"no sound", words}, []int{0}},
		{[]string{open, "one", "</image>", open, "two", "</image>", words},
			[]string{"user.text", "images.preparation_error", "user.text", "user.text", "images.unavailable", "user.text", "user.text"}, []string{"one", "two", words}, []int{0, 1}},
		// The place counts in the step, not in the message.
		{[]string{"Use tabs.", open, "no picture", "</image>", words}, []string{"agents_md.instructions", "user.text", "images.preparation_error", "user.text", "user.text"},
			[]string{"no picture", words}, []int{0}},
		{[]string{"<audio>", "no picture", "</audio>"}, []string{"user.text", "images.preparation_error", "user.text"}, []string{"<audio>", "no picture", "</audio>"}, []int{1}},
		{[]string{"<image>", "a word", "</image>"}, []string{"user.text", "user.text", "user.text"}, []string{"<image>", "a word", "</image>"}, nil},
	} {
		m := user(tc.parts...)
		m["internal_chat_message_metadata_passthrough"] = session.Doc{"content_item_kinds": anyList(tc.kinds)}
		events := decodeAll("response_item", m)[0].Events
		s := events[len(events)-1].Step
		var got []string
		for _, p := range s.Content {
			got = append(got, *p.Text)
		}
		if notes := s.Extensions.Facts().MediaNotes; !slices.Equal(got, tc.want) || !slices.Equal(notes, tc.notes) || s.ShownRole() != "user" {
			t.Errorf("%q is the %s's %q with the notes %v, want %q and %v", tc.parts, s.ShownRole(), got, notes, tc.want, tc.notes)
		}
	}
}

func anyList(texts []string) (out []any) {
	for _, text := range texts {
		out = append(out, text)
	}
	return out
}

// TestManyKinds: the time grows with the parts, not with their square.
func TestManyKinds(t *testing.T) {
	const n = 200_000
	content, kinds := make([]any, n), make([]any, n)
	for i := range n {
		content[i], kinds[i] = session.Doc{"type": "input_text", "text": "a"}, fmt.Sprint("kind", i)
	}
	start := time.Now()
	s := decodeAll("response_item", session.Doc{"type": "message", "role": "developer", "content": content,
		"internal_chat_message_metadata_passthrough": session.Doc{"content_item_kinds": kinds}})[0].Events[0].Step
	if got := len(s.Extensions.Facts().Injected.Kinds); got != n {
		t.Errorf("%d kinds, want %d", got, n)
	}
	if took := time.Since(start); took > 20*time.Second { // well under 1 s; with the square over 60 s
		t.Errorf("%d parts took %s", n, took)
	}
}

// TestNoErrorInInstructions looks for errors as the error-flag enricher
// does. The recordings have none, but the instructions speak of exceptions.
func TestNoErrorInInstructions(t *testing.T) {
	errorText := regexp.MustCompile(`\b(Error:|ENOENT|EACCES|exception|stack trace|exit code [^0])`)
	found := 0
	for name := range rollouts {
		for _, s := range steps(recordsOf(t, name)) {
			if errorText.MatchString(s.Text()) {
				found++
			}
			for _, text := range s.CheckedTexts() {
				if errorText.MatchString(text) {
					t.Errorf("%s: an error is seen in %.80q", name, text)
				}
			}
		}
	}
	if found == 0 {
		t.Error("no text of the recordings would be taken for an error, so nothing was tested")
	}
}

// TestNoTextTwice has the one case the design allows: a script prints what a
// command in it already printed. The files of a subagent and of a fork do
// not repeat their parent's. A text that did occur more than once, as often
// as said here, is in the rollout for each time.
func TestNoTextTwice(t *testing.T) {
	again := map[string]map[string]int{
		"m-running":           {"start\nend\n": 2},                                          // the same command, run twice
		"t-legacy-direct":     {"**Rechecking Burnside counts**": 3},                        // the model's titles
		"r-web-search-script": {"Example Domain (https://example.com/)\nTotal lines: 1": 2}, // a page opened, then looked into
	}
	for name := range rollouts {
		records := recordsOf(t, name)
		seen := map[string]int{}
		once := func(text string) { seen[text]++ }
		for _, s := range steps(records) {
			for _, p := range s.Content {
				if p.Text != nil {
					once(*p.Text)
				}
				if p.Reasoning != nil {
					once(p.Reasoning.Text)
				}
			}
			if s.Compaction != nil {
				once(s.Compaction.Summary)
			}
		}
		scripts := map[string]bool{}
		for _, a := range actions(records) {
			if a.Name == "exec" {
				scripts[a.ActionID] = true
			}
			if !scripts[a.ActionID] {
				once(a.OutputText())
			}
		}
		for text, n := range seen {
			if want := max(1, again[name][text]); text != "" && n != want {
				t.Errorf("%s: %d times in the records, want %d: %.80q", name, n, want, text)
			}
		}
		for text := range again[name] {
			if seen[text] == 0 {
				t.Errorf("%s: not in the records: %q", name, text)
			}
		}
	}
}

// TestEachResultHasACall holds for every action: it is a call, or adds to
// one on an earlier line. And no call has two results.
func TestEachResultHasACall(t *testing.T) {
	for name := range rollouts {
		called, answered := map[string]bool{}, map[string]bool{}
		for _, a := range actions(recordsOf(t, name)) {
			if a.Name != "" && called[a.ActionID] {
				t.Errorf("%s: two calls %s", name, a.ActionID)
			}
			if a.Name == "" && !called[a.ActionID] {
				t.Errorf("%s: %s has no call", name, a.ActionID)
			}
			called[a.ActionID] = true
			if a.Output != nil && answered[a.ActionID] {
				t.Errorf("%s: two results of %s", name, a.ActionID)
			}
			answered[a.ActionID] = answered[a.ActionID] || a.Output != nil
		}
		for id := range called {
			if !answered[id] {
				t.Errorf("%s: %s has no result", name, id)
			}
		}
	}
}

// TestUsageEqualsCodexsTotal sums the metrics and compares them with the
// total beside the last ones, which for a file that goes on from a base (a
// fork, or the second file of a thread) goes on from there.
func TestUsageEqualsCodexsTotal(t *testing.T) {
	total := func(rollout string, end int) (sum, codexs record.Metrics) {
		var thread string
		for _, l := range recorded(t, rollout) {
			if ordinal, ok := value.Number(value.Object(l.line)["ordinal"]); ok && ordinal >= end {
				break
			}
			r := codex.Decode(l.seq, l.line)
			if r.Native == "session_meta" && len(r.Events) > 0 {
				thread = r.ThreadID
			}
			if r.Native != "token_usage_record" {
				continue
			}
			if r.ThreadID != thread {
				t.Errorf("%s: usage of the thread %q in the file of %q", rollout, r.ThreadID, thread)
			}
			m := r.Events[0].Step.Metrics
			sum.InputTokens += m.InputTokens
			sum.OutputTokens += m.OutputTokens
			sum.CacheReadTokens += m.CacheReadTokens
			sum.CacheWriteTokens += m.CacheWriteTokens
			sum.ReasoningTokens += m.ReasoningTokens
			u := value.Object(value.Object(value.Object(l.line)["payload"])["thread_token_usage"])
			codexs = record.Metrics{
				InputTokens: value.Count(u["input_tokens"]), OutputTokens: value.Count(u["output_tokens"]),
				CacheReadTokens: value.Count(u["cached_input_tokens"]), CacheWriteTokens: value.Count(u["cache_write_input_tokens"]),
				ReasoningTokens: value.Count(u["reasoning_output_tokens"]),
			}
		}
		return sum, codexs
	}
	bases := map[string]string{"g-fork-child": "g-fork-parent-copy", "s-revert-second": "s-revert-first"}
	for name := range rollouts {
		sum, codexs := total(name, math.MaxInt)
		if base := bases[name]; base != "" {
			first := value.Object(value.Object(recorded(t, name)[0].line)["payload"])
			end, ok := value.Number(value.Object(first["history_base"])["end_ordinal_exclusive"])
			if !ok {
				t.Fatalf("%s has no base", name)
			}
			before, _ := total(base, end)
			codexs.InputTokens -= before.InputTokens
			codexs.OutputTokens -= before.OutputTokens
			codexs.CacheReadTokens -= before.CacheReadTokens
			codexs.ReasoningTokens -= before.ReasoningTokens
		}
		// A request the API refused has no usage.
		if refused := strings.HasPrefix(name, "l-api-error"); sum != codexs || (sum.InputTokens == 0) != refused {
			t.Errorf("%s: the sum is %+v, Codex's own total %+v", name, sum, codexs)
		}
	}
}

func shell(t testing.TB, a record.Action) record.ShellCommand {
	t.Helper()
	if a.Canonical == nil || a.Canonical.ShellCommand == nil {
		t.Fatalf("%s is no command: %s", a.ActionID, jsonText(t, a))
	}
	return *a.Canonical.ShellCommand
}

// TestCommandsOfAScript: what the script of a turn ran is there as if the
// model had called it, without the shell around it.
func TestCommandsOfAScript(t *testing.T) {
	records := recordsOf(t, "b-shell")
	var got []string
	for _, a := range actions(records) {
		if a.Name != "exec_command" {
			continue
		}
		c := shell(t, a)
		got = append(got, c.Command)
		if c.Cwd != "/tmp/scratch/codex-scratch" || c.ExitCode == nil || *c.ExitCode != 0 || a.Errored {
			t.Errorf("%q has the folder %q, the exit code %v and errored %v", c.Command, c.Cwd, c.ExitCode, a.Errored)
		}
		if a.StartTime == "" || a.EndTime < a.StartTime || a.Extensions.Facts().ResultKind != record.ResultBash {
			t.Errorf("%q ran from %q to %q, as %q", c.Command, a.StartTime, a.EndTime, a.Extensions.Facts().ResultKind)
		}
	}
	if want := []string{"ls", "cat notes.txt", "git status --short"}; !slices.Equal(got, want) {
		t.Errorf("the commands are %q, want %q", got, want)
	}
	if ms := lastTurn(t, records); ms != 6084 {
		t.Errorf("the turn took %d ms", ms)
	}
}

func lastTurn(t testing.TB, records []record.Record) int64 {
	t.Helper()
	var ms *int64
	for _, r := range records {
		for _, e := range r.Events {
			if e.Extension != nil && e.Extension.TurnDurationMs != nil {
				ms = e.Extension.TurnDurationMs
			}
		}
	}
	if ms == nil {
		t.Fatal("no turn has a duration")
	}
	return *ms
}

// TestCommandsOfTheModel: a call, the item and the output are one command
// in direct mode. The legacy mode has no item, but the same facts.
func TestCommandsOfTheModel(t *testing.T) {
	call, item, output := "a command the model called itself", "the item of the model's own command: it adds to the call",
		"the output of a command that failed"
	for name, lines := range map[string][]string{"direct": {call, item, output}, "legacy": {call, output}} {
		var records []record.Record
		for _, l := range lines {
			records = append(records, named(t, l))
		}
		a := folded(records)["call_1"]
		c := shell(t, a)
		if a.Name != "exec_command" || c.Command != "go test ./..." || c.Cwd != "/work/shop/api" || c.ExitCode == nil || *c.ExitCode != 1 || !a.Errored {
			t.Errorf("%s: %s", name, jsonText(t, a))
		}
		if out := a.Extensions.Facts().Stdout; out == nil || *out != "FAIL shop/api\n" {
			t.Errorf("%s: the output without its head is %v", name, out)
		}
	}
}

// decodeAll decodes payloads as the lines of one thread.
func decodeAll(typ string, payloads ...session.Doc) []record.Record {
	var out []record.Record
	for i, p := range payloads {
		out = append(out, codex.Decode(i, session.Doc{"type": typ, "payload": p}))
	}
	return out
}

func outputOf(id string, output any) session.Doc {
	return session.Doc{"type": "function_call_output", "call_id": id, "output": output}
}

// TestToolsOfAScript: a call no other line speaks of is whole, and what it
// did is in its arguments too, where search looks.
func TestToolsOfAScript(t *testing.T) {
	withOutput := regexp.MustCompile(`picture a script made|web search|a search|a page`)
	for line, want := range map[string]string{
		"a web search a script made":              `web_search {"queries":null,"query":"atif schema","type":"search"} {"type":"search","search":{"query":"atif schema","source":"web"}}`,
		"a picture a script made":                 `image_generation null {"type":"generate_media","generate_media":{"modality":"image","prompt":"a blue door"}}`,
		"a picture a script made, kept as a file": `image_generation null {"type":"generate_media","generate_media":{"modality":"image","prompt":"a green door"}}`,
		"a pause of a script":                     `sleep {"duration_ms":500} null`,
		"legacy mode, a page a script opened":     `web_search {"type":"open_page","url":"https://atif.example"} {"type":"web_fetch","web_fetch":{"url":"https://atif.example"}}`,
		"legacy migrated, a search of a script":   `web_search {"query":"atif steps","type":"search"} {"type":"search","search":{"query":"atif steps","source":"web"}}`,
		"legacy mode, a picture a script made":    `image_generation null {"type":"generate_media","generate_media":{"modality":"image","prompt":"a white door"}}`,
		"a picture a script looked at":            `view_image {"path":"/work/shot.png"} {"type":"file_read","file_read":{"path":"/work/shot.png"}}`,
		"a command on Windows":                    `exec_command {"cmd":"Get-ChildItem","workdir":"C:/work/shop"} {"type":"shell_command","shell_command":{"command":"Get-ChildItem","cwd":"C:/work/shop","exit_code":0}}`,
	} {
		r := named(t, line)
		if len(r.Events) != 1 || r.Events[0].Action == nil {
			t.Errorf("%s: %s", line, jsonText(t, r))
			continue
		}
		a := r.Events[0].Action
		if got := a.Name + " " + jsonText(t, a.Arguments) + " " + jsonText(t, a.Canonical); got != want {
			t.Errorf("%s\n got %s\nwant %s", line, got, want)
		}
		if a.Output == nil || a.Errored || a.Extensions.Facts().ResultKind == "" || (len(a.Output) == 1) != withOutput.MatchString(line) {
			t.Errorf("%s has the result %s", line, jsonText(t, a))
		}
	}
	if a := named(t, "a picture a script could not make").Events[0].Action; !a.Errored || a.Error == nil || a.Error.Code != "usageLimitExceeded" {
		t.Errorf("the picture that failed is %s", jsonText(t, a))
	}
	// The model's own call is on its own line, which has the arguments.
	if a := named(t, "the item of the model's own command: it adds to the call").Events[0].Action; a.Name != "" || a.Arguments != nil {
		t.Errorf("the item of a call repeats it: %s", jsonText(t, a))
	}
}

// TestPictureTheModelLookedAt: view_image is a file_read whoever called it.
// The model's own call has the path as the model wrote it; its item adds the
// full one and is neither a second call nor a result.
func TestPictureTheModelLookedAt(t *testing.T) {
	const full = "/tmp/scratch/q-direct/pebble.png"
	records := recordsOf(t, "q-direct")
	var got []string
	var id string
	for _, a := range actions(records) {
		if a.Canonical != nil && a.Canonical.FileRead != nil {
			got = append(got, fmt.Sprintf("%q %s %v %v %s", a.Name, jsonText(t, a.Arguments), a.Output != nil, a.Extensions != nil, a.Canonical.FileRead.Path))
			id = a.ActionID
		}
	}
	want := []string{`"view_image" {"path":"pebble.png"} false false pebble.png`, `"" null false false ` + full}
	if !slices.Equal(got, want) {
		t.Errorf("the lines of the call are\n%q, want\n%q", got, want)
	}
	a := folded(records)[id]
	if a.Name != "view_image" || a.Canonical == nil || a.Canonical.FileRead == nil || a.Canonical.FileRead.Path != full ||
		len(a.Output) != 1 || a.Output[0].Type != record.PartImage {
		t.Errorf("the call is %s", jsonText(t, a))
	}
	// Without a path nothing says what was read.
	for typ, payloads := range map[string][]string{
		"response_item": {`{"type":"function_call","name":"view_image","call_id":"a","arguments":"{}"}`,
			`{"type":"function_call","name":"view_image","call_id":"a","arguments":"{\"path\":[1]}"}`},
		"event_msg": {`{"type":"item_completed","item":{"type":"ImageView","id":"a"}}`,
			`{"type":"item_completed","item":{"type":"ImageView","id":"a","path":{}}}`},
	} {
		for _, payload := range payloads {
			line := tail.DecodeLine(`{"type":"` + typ + `","payload":` + payload + `}`)
			checkRecord(t, 1, line)
			for _, a := range actions([]record.Record{codex.Decode(1, line)}) {
				if a.Name == "" || a.Canonical != nil {
					t.Errorf("%s is %s", payload, jsonText(t, a))
				}
			}
		}
	}
}

// TestWebActions: the type of the action says what it was, not its fields.
func TestWebActions(t *testing.T) {
	for action, want := range map[string]string{
		`{"type":"search","query":"go"}`:                  `{"type":"search","search":{"query":"go","source":"web"}}`,
		`{"type":"open_page"}`:                            `{"type":"web_fetch","web_fetch":{}}`,
		`{"type":"find_in_page","pattern":"seed"}`:        `{"type":"web_fetch","web_fetch":{}}`,
		`{"type":"findInPage","url":"https://a.example"}`: `{"type":"web_fetch","web_fetch":{"url":"https://a.example"}}`,
		`{"type":"openPage","url":"https://a.example"}`:   `{"type":"web_fetch","web_fetch":{"url":"https://a.example"}}`,
		`{"type":"other"}`:                                `null`,
	} {
		line := tail.DecodeLine(`{"type":"response_item","payload":{"type":"web_search_call","id":"ws","action":` + action + `}}`)
		checkRecord(t, 1, line)
		if a := codex.Decode(1, line).Events[0].Action; a.Name != "web_search" || jsonText(t, a.Canonical) != want {
			t.Errorf("%s is %s, want %s", action, jsonText(t, a), want)
		}
	}
}

// TestAddressOfAPage: a script that looks into a page of an earlier search
// gives no address with the action, but the result has it. It is the address
// of a page only, never of a search's first hit.
func TestAddressOfAPage(t *testing.T) {
	const results = `"results":[{"type":"text_result","url":"https://a.example/"}]`
	for fields, want := range map[string]string{
		`"action":{"type":"findInPage","url":null,"pattern":"seed"},` + results:       `{"type":"web_fetch","web_fetch":{"url":"https://a.example/"}}`,
		`"action":{"type":"open_page"},` + results:                                    `{"type":"web_fetch","web_fetch":{"url":"https://a.example/"}}`,
		`"action":{"type":"openPage","url":"https://b.example/"},` + results:          `{"type":"web_fetch","web_fetch":{"url":"https://b.example/"}}`,
		`"action":{"type":"findInPage","url":null,"pattern":"seed"},"results":[]`:     `{"type":"web_fetch","web_fetch":{}}`,
		`"action":{"type":"findInPage","url":null,"pattern":"seed"},"results":["no"]`: `{"type":"web_fetch","web_fetch":{}}`,
		`"action":{"type":"search","query":"go"},` + results:                          `{"type":"search","search":{"query":"go","source":"web"}}`,
		`"action":{"type":"other"},` + results:                                        `null`,
	} {
		for _, raw := range []string{
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"Extension","kind":"web.search","id":"exec-a",` + fields + `}}}`,
			`{"type":"event_msg","payload":{"type":"web_search_end","call_id":"exec-a",` + fields + `}}`,
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"WebSearch","id":"exec-a",` + fields + `}}}`,
		} {
			line := tail.DecodeLine(raw)
			checkRecord(t, 1, line)
			if got := jsonText(t, codex.Decode(1, line).Events[0].Action.Canonical); got != want {
				t.Errorf("%s is %s, want %s", raw, got, want)
			}
		}
	}
}

// TestHitsOfAWebSearch: what a script's search found is the output of the
// action, a paragraph to a hit, in Codex's order. A damaged hit gives what
// can be read of it.
func TestHitsOfAWebSearch(t *testing.T) {
	const a, b = `{"type":"text_result","domain":"a.example","ref_id":"turn0search0","title":"A","url":"https://a.example/","snippet":"About a"}`,
		`{"type":"text_result","title":"B","url":"https://b.example/","snippet":" About\n\n b "}`
	for results, want := range map[string]string{
		`[` + b + `,` + a + `]`: "B (https://b.example/)\nAbout b\n\nA (https://a.example/)\nAbout a",
		`[{"title":"A"},{"url":"https://a.example/"},{"snippet":"About a"}]`:        "A\n\nhttps://a.example/\n\nAbout a",
		`[{"title":5,"url":["x"],"snippet":"About a"},null,"no",{},[],7,` + a + `]`: "About a\n\nA (https://a.example/)\nAbout a",
		`[{"title":" ","url":"","snippet":"\n"}]`:                                   "",
		`[]`:   "",
		`null`: "",
		`"no"`: "",
		a:      "",
	} {
		for _, raw := range []string{
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"Extension","kind":"web.search","id":"exec-a","action":{"type":"search","query":"go"},"results":` + results + `}}}`,
			`{"type":"event_msg","payload":{"type":"web_search_end","call_id":"exec-a","action":{"type":"search","query":"go"},"results":` + results + `}}`,
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"WebSearch","id":"exec-a","action":{"type":"search","query":"go"},"results":` + results + `}}}`,
		} {
			line := tail.DecodeLine(raw)
			checkRecord(t, 1, line)
			r := codex.Decode(1, line)
			got := r.Events[0].Action
			if got.Output == nil || got.OutputText() != want || (len(got.Output) == 0) != (want == "") || len(r.Notes) > 0 {
				t.Errorf("%s gives %s and the notes %q, want %q", raw, jsonText(t, got.Output), r.Notes, want)
			}
		}
	}
}

// TestHitsOfTheRecordings compares the output with the results of the line.
func TestHitsOfTheRecordings(t *testing.T) {
	for name, searches := range map[string]int{"r-web-search-script": 3, "t-legacy-script": 1} {
		for _, l := range recorded(t, name) {
			payload := value.Object(value.Object(l.line)["payload"])
			if item := value.Object(payload["item"]); item != nil {
				payload = item
			}
			results := value.List(payload["results"])
			if len(results) == 0 {
				continue
			}
			searches--
			rest := codex.Decode(l.seq, l.line).Events[0].Action.OutputText()
			if hits := strings.Count(rest, "\n\n") + 1; hits != len(results) {
				t.Errorf("%s has %d hits of %d", l.name, hits, len(results))
			}
			for i, hit := range results {
				for _, key := range []string{"title", "url", "snippet"} {
					_, after, found := strings.Cut(rest, strings.Join(strings.Fields(value.Str(value.Object(hit), key)), " "))
					if !found {
						t.Fatalf("%s: the %s of hit %d is not in its place in %q", l.name, key, i, rest)
					}
					rest = after
				}
			}
		}
		if searches != 0 {
			t.Errorf("%s: %d searches are missing", name, searches)
		}
	}
}

// TestPartsOfAnOutput has the parts no recording shows.
func TestPartsOfAnOutput(t *testing.T) {
	const sound = `{"type":"audio","source":{"media_type":"audio/wav","digest":"urn:sha256:709e80c88487a2411e1ee4dfb9f22a861492d20c4765150c0c794abd70f8147c"}}` // three zero bytes
	for part, want := range map[string]string{
		`{"type":"inputAudio","audioUrl":"data:audio/wav;base64,AAAA"}`:            sound,
		`{"type":"audio","mimeType":"audio/wav","data":"AAAA"}`:                    sound,
		`{"type":"resource","resource":{"uri":"file:///a.md","text":"the text"}}`:  `{"type":"text","text":"the text"}`,
		`{"type":"resource","resource":{"uri":"data:text/plain,secret-bytes"}}`:    `{"type":"data","data":{"type":"resource"}}`,
		`{"type":"resource_link","uri":"https://atif.example/a.md","name":"a.md"}`: `{"type":"data","data":{"type":"resource_link","uri":"https://atif.example/a.md"}}`,
		`{"type":"encrypted_content","encrypted_content":"secret-bytes"}`:          `{"type":"data","data":{"type":"encrypted_content"}}`,
	} {
		line := tail.DecodeLine(`{"type":"response_item","payload":{"type":"function_call_output","call_id":"a","output":[` + part + `]}}`)
		if got := jsonText(t, codex.Decode(1, line).Events[0].Action.Output); got != "["+want+"]" {
			t.Errorf("%s is %s, want %s", part, got, want)
		}
	}
	line := tail.DecodeLine(`{"type":"inter_agent_communication","payload":{"author":"/root","content":"","encrypted_content":"secret-bytes"}}`)
	if got := jsonText(t, codex.Decode(1, line).Events[0].Step.Content); got != `[{"type":"data","data":{"type":"encrypted_content"}}]` {
		t.Errorf("an encrypted message between agents is %s", got)
	}
}

// TestHeadOfAnOutput: a chunk is what only a command gives, also when the
// head has neither an exit code nor a session.
func TestHeadOfAnOutput(t *testing.T) {
	a := *decodeAll("response_item", outputOf("a", "Chunk ID: a1\nWall time: 0.1 seconds\nOutput:\nhello"))[0].Events[0].Action
	if f := a.Extensions.Facts(); f.ResultKind != "bash" || f.Stdout == nil || *f.Stdout != "hello" {
		t.Errorf("the output of a command is %s", jsonText(t, a))
	}
}

// TestCommandThatStillRuns: a call that returned before its command ended is
// no success. The later item of the same call says how it ended.
func TestCommandThatStillRuns(t *testing.T) {
	first := codex.Decode(1, session.Doc{"type": "response_item", "payload": outputOf("call_1",
		"Chunk ID: a1\nWall time: 10.0000 seconds\nProcess running with session ID 4711\nOutput:\nok shop/a\n")})
	records := []record.Record{named(t, "a command the model called itself"), first,
		named(t, "the item of the model's own command: it adds to the call")}
	result := first.Events[0].Action
	if f := result.Extensions.Facts(); f.Status != record.StatusRunning || f.ResultKind != record.ResultBash || result.Errored || result.Canonical != nil {
		t.Errorf("the result of the running command is %s", jsonText(t, result))
	}
	// The status stays on the joined action; the exit code overrules it.
	if a := folded(records)["call_1"]; !a.Errored || *shell(t, a).ExitCode != 1 || a.Extensions.Facts().Status != record.StatusRunning {
		t.Errorf("the command ended as %s", jsonText(t, a))
	}
	last := decodeAll("response_item", outputOf("call_2", "Chunk ID: a2\nWall time: 1.0000 seconds\nProcess exited with code 1\nOutput:\nFAIL\n"))
	if a := last[0].Events[0].Action; a.Extensions.Facts().Status != "" {
		t.Errorf("a command that ended is %s", jsonText(t, a))
	}
	if a := named(t, "a script that still runs").Events[0].Action; a.Extensions.Facts().Status != record.StatusRunning || a.Errored {
		t.Errorf("a script that still runs is %s", jsonText(t, a))
	}
}

// TestCommandsThatRanOn: recorded commands that had not ended when the call
// returned. How each ended is on the item, wherever that stands.
func TestCommandsThatRanOn(t *testing.T) {
	for _, tc := range []struct {
		rollout, id, output string
		code                int
	}{
		{"q-direct", "call_14198e7b21734f98aff161c1fc5464a0", "start\n", 0},
		{"m-running", "exec-216deff8-28c5-469d-a2e7-3ef5846719b7", "start\nend\n", 0},
		{"m-running", "exec-d5e310d4-d007-4d33-a1cc-c92ab4202b32", "start\nend\n", 0},
		{"v-script-tools", "exec-12d7f0f0-2045-48dd-89fd-db444b720914", "start\n", -1}, // killed at the end
	} {
		a := folded(recordsOf(t, tc.rollout))[tc.id]
		output := a.OutputText()
		if out := a.Extensions.Facts().Stdout; out != nil {
			output = *out
		}
		c := shell(t, a)
		if c.Command != "./slow.sh" || c.ExitCode == nil || *c.ExitCode != tc.code || a.Errored != (tc.code != 0) || output != tc.output {
			t.Errorf("%s: %s", tc.rollout, jsonText(t, a))
		}
	}
	// A script that goes on answers with its state, and the wait with the rest.
	calls := folded(recordsOf(t, "m-running"))
	script, wait := calls["call_fd0ffa6613134f7681cba21a7e406a69"], calls["call_675dbba3d5924b52b6feb3271fcf8a79"]
	if script.Extensions.Facts().Status != record.StatusRunning || script.Errored ||
		wait.Name != "wait" || wait.Extensions.Facts().Status != "" || !strings.HasPrefix(wait.OutputText(), "Script completed\n") {
		t.Errorf("the script is %s\nand the wait %s", jsonText(t, script), jsonText(t, wait))
	}
}

// TestSecondFileOfAThread: the file Codex began when turns were taken back
// starts with a session_meta of the same thread, at the ordinal of its base.
func TestSecondFileOfAThread(t *testing.T) {
	first, second := recorded(t, "s-revert-first")[0], recorded(t, "s-revert-second")[0]
	line := value.Object(second.line)
	ordinal, _ := value.Number(line["ordinal"])
	if ordinal != 19 {
		t.Fatalf("the second file starts at the ordinal %d", ordinal)
	}
	whole, r := codex.Decode(0, first.line), codex.Decode(ordinal, line)
	if len(r.Events) != 1 || r.Events[0].Trajectory == nil || r.ThreadID == "" || r.ThreadID != whole.ThreadID {
		t.Errorf("it starts with %s, the first file with %s", jsonText(t, r), jsonText(t, whole))
	}
	// Were it a copy, it would stand at another ordinal.
	line["ordinal"] = 20.0
	if r := codex.Decode(20, line); len(r.Events) != 0 {
		t.Errorf("a copied session_meta gives %s", jsonText(t, r))
	}
}

// TestCommandsOfOlderVersions: they have no items, so the call and its
// output say all.
func TestCommandsOfOlderVersions(t *testing.T) {
	for _, tc := range []struct {
		call, output, id string
		code             int
		stdout           string
	}{
		{"a shell call of an older version", "its output, which is JSON", "call_4", 1, "1 failing\n"},
		{"the command tool of 0.80 to 0.130", "its output, which has a head", "call_28", 0, "3 passing\n"},
	} {
		a := folded([]record.Record{named(t, tc.call), named(t, tc.output)})[tc.id]
		c, f := shell(t, a), a.Extensions.Facts()
		if c.Command != "npm test" || c.Cwd != "/work/shop" || c.ExitCode == nil || *c.ExitCode != tc.code || a.Errored != (tc.code != 0) ||
			f.ResultKind != record.ResultBash || f.Stdout == nil || *f.Stdout != tc.stdout {
			t.Errorf("%s: %s", tc.call, jsonText(t, a))
		}
	}
	old := decodeAll("response_item", session.Doc{"type": "function_call", "call_id": "a", "name": "container.exec", "arguments": `{"command":["bash","-lc","ls"]}`})
	if c := shell(t, *old[0].Events[0].Action); c.Command != "ls" {
		t.Errorf("container.exec runs %q", c.Command)
	}
	if a := named(t, "the output of a patch of an older version").Events[0].Action; !a.Errored || a.Canonical != nil {
		t.Errorf("a patch that failed is %s", jsonText(t, a))
	}
	// Only the whole text as Codex writes it is read so.
	for _, text := range []string{`{"output":"x"}`, `{"output":"x","metadata":{}}`, `{"output":"x","metadata":{"exit_code":1}} and more`, `{"output":`} {
		if a := decodeAll("response_item", outputOf("a", text))[0].Events[0].Action; a.Errored || a.Extensions.Facts().ResultKind != record.ResultText {
			t.Errorf("%s is %s", text, jsonText(t, a))
		}
	}
}

// TestRefusals: a reader tells a call that was refused from one that failed.
func TestRefusals(t *testing.T) {
	refused := func(a record.Action) bool { return a.Errored && a.Error != nil && a.Error.Code == "declined" }
	const launch = `exec_command failed: CreateProcess { message: "Rejected(\"%s\")" }`
	// The calls the recordings have refused, each with what the model was told
	// or, for a call of a script, what its item says.
	want := map[string][]string{
		"i-env-mcp": {"mcp__envdump__dump_env: MCP tool call requires approval, but approval policy is never"},
		"o-refused": {"exec_command: "},
		"p-policy-direct": {
			"apply_patch: patch rejected: writing is blocked by read-only sandbox; rejected by user approval settings",
			"exec_command: approval policy is Never; reject command — you cannot ask for escalated permissions if the approval policy is Never",
			"exec_command: " + fmt.Sprintf(launch, "`/bin/bash -lc 'cat colours.txt'` rejected: guess the colours first"),
		},
		"u-declined-direct": {
			"apply_patch: patch rejected by user",
			"exec_command: " + fmt.Sprintf(launch, "rejected by user"),
			"mcp__abacus__add: Wall time: 0.0063 seconds\nOutput:\nuser rejected MCP tool call",
		},
		"u-declined-script": {"apply_patch: patch rejected by user", "exec_command: ", "mcp__abacus__add: user rejected MCP tool call"},
	}
	for name := range rollouts {
		var got []string
		for _, a := range folded(recordsOf(t, name)) {
			if refused(a) {
				got = append(got, a.Name+": "+a.OutputText())
			}
		}
		if slices.Sort(got); !slices.Equal(got, want[name]) {
			t.Errorf("%s: refused are\n%q, want\n%q", name, got, want[name])
		}
	}
	// A script that did not catch the refusal of a call failed; nobody
	// refused the script. Of what the policy refused there is no item.
	n := 0
	for _, a := range folded(recordsOf(t, "p-policy-script")) {
		if a.Name != "exec" || !a.Errored || a.Error == nil || a.Error.Code != "" || !strings.HasSuffix(a.OutputText(), "\nScript error:\n"+a.Error.Message) {
			t.Errorf("of the scripts with a refused command one is %s", jsonText(t, a))
		}
		n++
	}
	if n != 2 {
		t.Errorf("%d calls in p-policy-script, want 2", n)
	}

	mcp := func(text string) []any {
		return []any{session.Doc{"type": "input_text", "text": "Wall time: 0.0012 seconds\nOutput:"}, session.Doc{"type": "input_text", "text": text}}
	}
	decoded := func(output any) record.Action {
		return *decodeAll("response_item", outputOf("a", output))[0].Events[0].Action
	}
	// Each reason is a text of Codex's source, in full but for what varies.
	reasons := []string{
		"MCP tool call requires approval, but approval policy is never",
		"user rejected MCP tool call",
		"user cancelled MCP tool call",
		"MCP tool call cancelled before approval",
		"MCP tool call cancelled: interactive approval is unavailable in exec mode",
		"MCP tool call blocked by app configuration",
		"MCP tool approval via request_user_input requires the root thread. Ask the parent agent to handle this request.",
		"rejected by user",
		"rejected by configuration",
		"Managed command policy requires human approval, but this session requires automatic review.",
		"Managed command policy requires a one-time human approval.",
		"approval required by policy, but AskForApproval is set to Never",
		"approval required by policy rule, but AskForApproval::Granular.rules is false",
		"approval request failed",
		"exec command rejected by user",
		"patch rejected by user",
		"patch rejected: writing outside of the project",
		"write_stdin rejected: rejected by user",
		"automatic approval review denied the action",
		"Automatic approval review failed: no answer",
		"The automatic permission approval review did not finish before its deadline. Do not assume the action is unsafe.",
		"This action was rejected due to unacceptable risk.\nReason: it deletes the build",
		"`rm -rf /` rejected: blocked by policy",
		"`git push\nnow` rejected: approval required by policy",
		"approval policy is Never; reject command — you cannot ask for escalated permissions if the approval policy is Never",
		"Command blocked by PreToolUse hook: no",
		"Tool call blocked by PreToolUse hook: no. Tool: find_issue",
	}
	for _, reason := range reasons {
		item := codex.Decode(1, session.Doc{"type": "event_msg", "payload": session.Doc{"type": "item_completed", "item": session.Doc{
			"type": "McpToolCall", "id": "exec-1", "server": "s", "tool": "t", "status": "failed", "error": session.Doc{"message": reason}}}})
		escaped := strings.ReplaceAll(reason, "\n", `\\n`)
		for where, a := range map[string]record.Action{
			"an output": decoded(reason), "a launch": decoded(fmt.Sprintf(launch, escaped)), "the output of an MCP tool": decoded(mcp(reason)),
			"an item": *item.Events[0].Action,
		} {
			if !refused(a) {
				t.Errorf("%q is no refusal as %s", reason, where)
			}
		}
	}
	// Versions that gave a refused command an exit code made it up.
	old := codex.Decode(1, session.Doc{"type": "event_msg", "payload": session.Doc{"type": "item_completed", "item": session.Doc{
		"type": "CommandExecution", "id": "exec-1", "command": []any{"ls"}, "status": "declined", "exit_code": -1.0}}}).Events[0].Action
	if !refused(*old) || shell(t, *old).ExitCode != nil {
		t.Errorf("a refused command with an exit code is %s", jsonText(t, old))
	}
	long := decoded(`exec_command failed: CreateProcess { message: "Rejected(\"` + "`rm -rf a b c…120 chars truncated…y z`" + `\")" }`)
	if !refused(long) {
		t.Error("a refusal that was cut is none")
	}
	for _, output := range []any{
		"unsupported call: x", "aborted by user after 1.0s", "the user rejected MCP tool call", "3 commits rejected: none", "",
		"Exit code: 1\nWall time: 1 seconds\nOutput:\nrejected by user",
		fmt.Sprintf(launch, "No such file or directory (os error 2)"),
		`exec_command failed: ProcessFailed { message: "rejected by user" }`,
		mcp("Issue 7 was rejected by user 12"),
		[]any{session.Doc{"type": "input_text", "text": "rejected by user"}},
	} {
		if refused(decoded(output)) {
			t.Errorf("%q is a refusal", output)
		}
	}
}

// TestFailures has a text for each way Codex says it could not run a call.
func TestFailures(t *testing.T) {
	for _, text := range []string{
		"unsupported call: fetch_all",
		"unsupported custom tool call: fetch_all",
		"aborted before dispatch",
		"failed to parse function arguments: missing field `cmd` at line 1 column 2",
		`exec_command failed: ProcessFailed { message: "gone" }`,
		"write_stdin failed: Unknown process id 7",
		"apply_patch verification failed: invalid patch",
		"failed to parse apply_patch: no hunks",
		"execution error: Io(NotFound)",
	} {
		if a := decodeAll("response_item", outputOf("a", text))[0].Events[0].Action; !a.Errored || a.Error != nil {
			t.Errorf("%q is %s", text, jsonText(t, a))
		}
	}
}

func TestSubagentOfTheParent(t *testing.T) {
	const child = "01a29e9a-399d-74a1-ac0c-986c28ea9345"
	parent := recordsOf(t, "d-subagent-parent")
	spawn := folded(parent)["call_5c5df2a6035145deae75f8d1a1e9d95b"]
	if spawn.Name != "spawn_agent" || spawn.Canonical.Subagent == nil || spawn.Canonical.Subagent.TrajectoryID != child || spawn.Output == nil {
		t.Errorf("the spawn is %s", jsonText(t, spawn))
	}
	// What the subagent returned is joined to its call by the author.
	var returned []string
	for _, s := range steps(parent) {
		if author := s.Extensions.Facts().Author; author != "" && spawn.OutputText() == `{"task_name":"`+author+`"}` {
			returned = append(returned, s.Text())
		}
	}
	if len(returned) != 1 || !strings.HasSuffix(returned[0], "\n3 lines.") {
		t.Errorf("the subagent returned %q", returned)
	}
	first := recordsOf(t, "d-subagent-child")[0]
	if first.ThreadID != child || first.SessionID != parent[0].ThreadID {
		t.Errorf("the child's file is of the thread %q in the session %q", first.ThreadID, first.SessionID)
	}
	if of := first.Events[0].Trajectory; of.ParentTrajectoryID != parent[0].ThreadID || of.ParentReason != "subagent" {
		t.Errorf("its parent is %q (%s)", of.ParentTrajectoryID, of.ParentReason)
	}
	fork := recordsOf(t, "g-fork-child")[0].Events[0].Trajectory
	if fork.ParentTrajectoryID != recordsOf(t, "g-fork-parent-copy")[0].ThreadID || fork.ParentReason != "fork" {
		t.Errorf("the parent of the fork is %q (%s)", fork.ParentTrajectoryID, fork.ParentReason)
	}
}

// TestParentOfASubagent: which field names it differs by version and source.
func TestParentOfASubagent(t *testing.T) {
	for meta, want := range map[string]string{
		`"parent_thread_id":"t-p","source":"cli"`: "t-p",
		`"source":{"subagent":{"thread_spawn":{"parent_thread_id":"t-p","depth":1}}},"forked_from_id":"t-other"`: "t-p",
		`"source":{"subagent":"review"}`: "t-root",
		`"source":"cli"`:                 "",
	} {
		line := tail.DecodeLine(`{"type":"session_meta","payload":{"id":"t-1","session_id":"t-root",` + meta + `}}`)
		of := codex.Decode(0, line).Events[0].Trajectory
		if of.ParentTrajectoryID != want || (of.ParentReason == "subagent") != (want != "") {
			t.Errorf("%s: the parent is %q (%s), want %q", meta, of.ParentTrajectoryID, of.ParentReason, want)
		}
	}
	own := tail.DecodeLine(`{"type":"session_meta","payload":{"id":"t-1","session_id":"t-1","source":{"subagent":"review"}}}`)
	if of := codex.Decode(0, own).Events[0].Trajectory; of.ParentTrajectoryID != "" {
		t.Errorf("a thread is its own parent %q", of.ParentTrajectoryID)
	}
}

// TestFailedItems has the ways an item says that its call failed.
func TestFailedItems(t *testing.T) {
	for item, want := range map[string]bool{
		`"type":"McpToolCall","server":"s","tool":"t","status":"completed","result":{"content":[],"isError":true}`:  true,
		`"type":"McpToolCall","server":"s","tool":"t","status":"completed","result":{"content":[],"isError":false}`: false,
		`"type":"McpToolCall","server":"s","tool":"t","status":"failed"`:                                            true,
		`"type":"McpToolCall","server":"s","tool":"t","error":{"message":"gone"}`:                                   true,
		`"type":"DynamicToolCall","tool":"t","status":"completed","success":false`:                                  true,
		`"type":"DynamicToolCall","tool":"t","status":"failed"`:                                                     true,
		`"type":"DynamicToolCall","tool":"t","status":"completed","success":true`:                                   false,
		`"type":"FileChange","changes":{},"success":false`:                                                          true,
		`"type":"FileChange","changes":{},"status":"completed"`:                                                     false,
		`"type":"CollabAgentToolCall","tool":"wait","status":"failed"`:                                              true,
		`"type":"Extension","kind":"image_gen.generation","status":"failed","result":""`:                            true,
	} {
		line := tail.DecodeLine(`{"type":"event_msg","payload":{"type":"item_completed","item":{"id":"exec-1",` + item + `}}}`)
		if a := codex.Decode(1, line).Events[0].Action; a.Errored != want || a.Error != nil {
			t.Errorf("%s is %s, want errored %v", item, jsonText(t, a), want)
		}
	}
}

func TestInterruptedTurn(t *testing.T) {
	records := recordsOf(t, "h-interrupt")
	var ends []string
	for _, s := range steps(records) {
		if s.StopReason != "" {
			ends = append(ends, s.StopReason)
		}
	}
	if !slices.Equal(ends, []string{"cancelled"}) || lastTurn(t, records) != 10044 {
		t.Errorf("the turn ended as %q after %d ms", ends, lastTurn(t, records))
	}
	script := folded(records)["call_c4301b7ce36f4640822d5ec464295114"]
	if !script.Errored || !script.Extensions.Facts().Interrupted {
		t.Errorf("the script it stopped is %s", jsonText(t, script))
	}
}

// TestTurnThatFailed: the error is a system step, by which a reader knows
// one of the API, before what else the line says.
func TestTurnThatFailed(t *testing.T) {
	for line, want := range map[string]record.ErrorInfo{
		"a turn that ended in an error of the API": {Code: "502", Message: "stream disconnected before completion"},
		"a turn that ended at the usage limit":     {Code: "usage_limit_exceeded", Message: "You've hit your usage limit."},
		"l-api-error-model": {Code: "model_not_found",
			Message: "The 'no-such-model' model is not supported when using Codex with a ChatGPT account."},
		"l-api-error-network": {Code: "http_connection_failed", Message: "Connection failed: error sending request"},
	} {
		var s []record.Step
		if rollouts[line] != "" {
			s = steps(recordsOf(t, line))
			s = s[len(s)-2:]
		} else {
			s = steps([]record.Record{named(t, line)})
		}
		if len(s) != 2 || s[0].Source != record.SourceSystem || s[0].Error == nil || *s[0].Error != want ||
			s[1].Source != record.SourceAgent || s[1].StopReason != "errored" || s[1].Error != nil {
			t.Errorf("%s: %s", line, jsonText(t, s))
		}
	}
	// The older name of the record.
	old := decodeAll("event_msg", session.Doc{"type": "turn_complete", "error": session.Doc{"message": "gone"}})
	if s := steps(old); len(s) != 2 || s[0].Error == nil || s[0].Error.Message != "gone" {
		t.Errorf("turn_complete gives %s", jsonText(t, old))
	}
}

// TestCompaction: the history that replaced the old one is no message.
func TestCompaction(t *testing.T) {
	n := 0
	for _, r := range recordsOf(t, "e-compact") {
		if r.Native == "compacted" {
			n++
			if len(r.Events) != 1 || r.Events[0].Step.Compaction == nil {
				t.Errorf("the record of a compaction is %s", jsonText(t, r))
			}
		}
	}
	if n != 1 {
		t.Errorf("%d compactions, want 1", n)
	}
}

// TestCommandLines has the ways a command and its folder are written.
func TestCommandLines(t *testing.T) {
	const opaque = "file:///%00/bad/path/"
	for _, tc := range []struct {
		argv      []any
		cwd       string
		want, dir string
	}{
		{[]any{"/bin/bash", "-lc", "ls -l"}, "file:///work", "ls -l", "/work"},
		{[]any{"zsh", "-c", "a && b"}, "/work", "a && b", "/work"},
		{[]any{"/bin/sh", "-c", "a\nb"}, "file://localhost/work/my%20shop", "a\nb", "/work/my shop"},
		{[]any{"powershell.exe", "-Command", "dir"}, "file:///C:/work", "dir", "C:/work"},
		{[]any{`C:\Windows\System32\cmd.exe`, "/c", "dir"}, "file://share/work", "dir", "//share/work"},
		{[]any{"git", "commit", "-m", "it's"}, "", `git commit -m 'it'\''s'`, ""},
		{[]any{"echo"}, "file:///a%zz", "echo", "/a%zz"},
		{[]any{"echo"}, "file://localhost/a%zz", "echo", "/a%zz"},
		{[]any{"echo"}, "FILE:///work", "echo", "FILE:///work"},
		{[]any{"echo"}, "file:///work/a#b", "echo", "/work/a"},
		// Only what Codex puts around a script is taken off.
		{[]any{"pwsh", "-NoLogo", "-NonInteractive", "-Command", "dir"}, "", "dir", ""},
		{[]any{"cmd", "/c", "rm", "-rf", "/c", "ok"}, "", "cmd /c rm -rf /c ok", ""},
		{[]any{"powershell", "-Command", "Remove-Item", "-Command", "x"}, "", "powershell -Command Remove-Item -Command x", ""},
		{[]any{"powershell.exe", "-File", "-Command", "x"}, "", "powershell.exe -File -Command x", ""},
		{[]any{"rm", 5.0, "x"}, "", "rm 5 x", ""},
		{[]any{"bash", "-lc", 5.0, "x"}, "", "bash -lc 5 x", ""},
		// Paths without an address of their own: utils/path-uri/src/lib.rs.
		{[]any{"ls"}, opaque + "L3RtcC9hAGI", "ls", ""},
		{[]any{"ls"}, opaque + "L3RtcC_DvA", "ls", "/tmp/ü"},
		{[]any{"ls"}, opaque + "XABcAC4AXABwAGkAcABlAA", "ls", `\\.\pipe`},
		{[]any{"ls"}, opaque + "no base64!", "ls", ""},
		{[]any{"ls"}, "file:///a%00b", "ls", ""},
		{nil, "", "", ""},
	} {
		line := session.Doc{"type": "event_msg", "payload": session.Doc{"type": "item_completed", "item": session.Doc{
			"type": "CommandExecution", "id": "exec-1", "command": tc.argv, "cwd": tc.cwd}}}
		if c := shell(t, *codex.Decode(1, line).Events[0].Action); c.Command != tc.want || c.Cwd != tc.dir {
			t.Errorf("%q in %q is %q in %q, want %q in %q", tc.argv, tc.cwd, c.Command, c.Cwd, tc.want, tc.dir)
		}
	}
}

// TestStoredHoldsNoText looks for the texts of the synthetic lines in what
// is kept of their records.
func TestStoredHoldsNoText(t *testing.T) {
	for _, l := range fixture(t) {
		r := codex.Decode(l.seq, l.line)
		stored := jsonText(t, r.Stored())
		for _, e := range r.Events {
			var texts []string
			if e.Step != nil {
				texts = append(texts, e.Step.Text())
			}
			if a := e.Action; a != nil {
				texts = append(texts, a.OutputText())
				if c := a.Canonical; c != nil && c.ShellCommand != nil {
					texts = append(texts, c.ShellCommand.Command)
				}
				if a.Name == "web_search" { // the hits one by one
					texts = append(texts, strings.Split(a.OutputText(), "\n")...)
				}
				if c := a.Canonical; c != nil && c.FileRead != nil {
					texts = append(texts, c.FileRead.Path)
				}
				if c := a.Canonical; c != nil && c.FileWrite != nil {
					texts = append(texts, c.FileWrite.Path, c.FileWrite.Diff)
				}
			}
			for _, text := range texts {
				if len(text) > 4 && strings.Contains(stored, text) {
					t.Errorf("%s: %q is in the stored record %s", l.name, text, stored)
				}
			}
		}
	}
}

// TestPatchWithoutPaths: ATIF wants the path of every action of a multi.
func TestPatchWithoutPaths(t *testing.T) {
	const edit = "*** Update File: a\n@@\n-x\n+y\n"
	for body, want := range map[string]string{
		edit + "*** Update File: ":                    "a",
		edit + "*** Delete File: ":                    "a",
		edit + "*** Add File: \n+x":                   "a",
		edit + "*** Update File: b\n \n*** Move to: ": "a",
		edit + "*** Update File: \n*** Move to: b":    "a",
		"*** Update File: ":                           "",
	} {
		line := session.Doc{"type": "response_item", "payload": session.Doc{
			"type": "custom_tool_call", "call_id": "a", "name": "apply_patch", "input": "*** Begin Patch\n" + body + "\n*** End Patch"}}
		checkRecord(t, 1, line)
		c := codex.Decode(1, line).Events[0].Action.Canonical
		if c.FileWrite == nil || c.FileWrite.Path != want {
			t.Errorf("%q writes %s, want the file %q", body, jsonText(t, c), want)
		}
	}
}

// TestFailedMCPCallSaysWhy: only the item says that the model's own call of an
// MCP tool failed, so it says why too. A script's call holds its output.
func TestFailedMCPCallSaysWhy(t *testing.T) {
	for item, want := range map[string]*record.ErrorInfo{
		`"id":"call_1","status":"failed","result":{"content":[{"type":"text","text":"never weighed"}],"isError":true}`: {Message: "never weighed"},
		`"id":"call_1","status":"failed","error":{"message":"gone"}`:                                                   {Message: "gone"},
		`"id":"call_1","status":"failed","error":{"message":"user rejected MCP tool call"}`:                            {Code: "declined", Message: "user rejected MCP tool call"},
		`"id":"call_1","status":"failed"`:                                                                              nil,
		`"id":"call_1","status":"completed","result":{"content":[{"type":"text","text":"5"}],"isError":false}`:         nil,
		`"id":"exec-1","status":"failed","result":{"content":[{"type":"text","text":"never weighed"}]}`:                nil,
	} {
		line := tail.DecodeLine(`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","server":"s","tool":"t",` + item + `}}}`)
		if a := codex.Decode(1, line).Events[0].Action; !reflect.DeepEqual(a.Error, want) {
			t.Errorf("%s has the error %s, want %s", item, jsonText(t, a.Error), jsonText(t, want))
		}
	}
}
