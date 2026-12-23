package codex

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// nestedID begins the id of a call that a script made. The model made only
// the call of the script, so no other line speaks of the nested one.
const nestedID = "exec-"

// turnItem reads the item of an item_completed. Most texts are copies of a
// response_item; what tools did is told in full only here.
func (d *decoder) turnItem(item session.Doc, at times) {
	id := value.Str(item, "id")
	switch typ := value.Str(item, "type"); typ {
	case "CommandExecution":
		d.command(id, item, at)
	case "FileChange":
		d.fileChange(id, item, at)
	case "McpToolCall":
		d.mcpCall(id, item, at)
	case "SubAgentActivity":
		d.subagentActivity(id, item, at)
	case "CollabAgentToolCall":
		d.collabCall(id, item, at)
	case "AgentMessage":
		if value.Str(item, "delivery") == asyncDelivery {
			var content []any
			for _, c := range value.List(item["content"]) { // of type "Text"
				content = append(content, session.Doc{"type": "text", "text": value.Object(c)["text"]})
			}
			d.reply(content)
		}
	case "Reasoning":
		d.reasoning(false, value.List(item["raw_content"])...)
	case "DynamicToolCall":
		// The model's own call has lines of its own, which say all of it.
		if strings.HasPrefix(id, nestedID) {
			d.dynamicCall(id, item, at)
		}
	case "ImageView":
		d.imageView(id, item, at)
	case "Extension":
		d.extension(id, value.Str(item, "kind"), item, at)
	case "WebSearch":
		// A copy of what the provider ran or, in a rollout migrated from the
		// legacy mode, a script's own search, which its id tells apart.
		d.extension(id, extensionSearch, item, at)
	default:
		if !slices.Contains(quietTurnItems, typ) {
			d.note("the type of the item is unknown")
		}
	}
}

// done records what an item says of a call. It is call and result in one
// unless the call is the model's own, whose output is on a line of its own:
// then it adds to that call what the other lines do not have.
func (d *decoder) done(a record.Action, nested bool, at times, facts record.ActionFacts) {
	a.StartTime, a.EndTime = at.start, at.end
	if nested || a.ActionID == "" {
		a.ActionID = d.idOf(a.ActionID)
		a.Extensions = record.Extend(facts)
	} else {
		a.Name, a.Arguments, a.Output = "", nil, nil
	}
	d.action(a)
}

func (d *decoder) command(id string, item session.Doc, at times) {
	c := d.shellCommand(item["command"], value.Str(item, "cwd"))
	d.Cwd = c.ShellCommand.Cwd
	a := record.Action{ActionID: id, Name: toolCommand, Output: d.parts(textOf(item["aggregated_output"])), Canonical: c,
		// As the model would have given them: the script may build the
		// command, and then no other text of the rollout has it.
		Arguments: textArguments("cmd", c.ShellCommand.Command, "workdir", c.ShellCommand.Cwd)}
	a.Errored, a.Error = failed(item)
	// One that was refused never ran; its exit code is made up.
	if code, ok := value.Number(item["exit_code"]); ok && a.Error == nil {
		c.ShellCommand.ExitCode = &code
	}
	// What the user typed is no call of the model's.
	byUser := value.Str(item, "source") == "user_shell"
	d.done(a, byUser || strings.HasPrefix(id, nestedID), at, record.ActionFacts{ResultKind: record.ResultBash, ByUser: byUser})
}

// failed reads the status of an item, which some write in another case.
func failed(item session.Doc) (bool, *record.ErrorInfo) {
	switch value.Str(item, "status") {
	case "failed":
		return true, nil
	case "declined":
		return true, &record.ErrorInfo{Code: declined}
	}
	return false, nil
}

// textOf is v when it is a text and otherwise nothing.
func textOf(v any) string {
	s, _ := v.(string)
	return s
}

// fileChange reads a patch: an item, or the patch_apply_end of the legacy
// mode, which has the same fields.
func (d *decoder) fileChange(id string, item session.Doc, at times) {
	a := record.Action{ActionID: id, Name: toolPatch, Output: d.parts([]any{
		session.Doc{"type": "text", "text": textOf(item["stdout"])},
		session.Doc{"type": "text", "text": textOf(item["stderr"])},
	})}
	a.Errored, a.Error = failed(item)
	if item["success"] == false {
		a.Errored = true
	}
	// The changes are those that were asked for. Of a patch that was not
	// applied they show no lines, or a reader would count them.
	a.Canonical = several(changes(value.Object(item["changes"]), !a.Errored))
	kind := record.ResultEdit
	if w := a.Canonical.FileWrite; a.Errored {
		kind = record.ResultText
	} else if w != nil && w.Operation == record.WriteCreate {
		kind = record.ResultWrite
	}
	d.done(a, strings.HasPrefix(id, nestedID), at, record.ActionFacts{ResultKind: kind})
}

// changes is what a patch did to each file, sorted by path: a rollout has
// them in no order. The diffs and their counts are there only when applied.
func changes(files session.Doc, applied bool) []record.Canonical {
	var out []record.Canonical
	write := func(w record.FileWrite) {
		if !applied {
			w = record.FileWrite{Path: w.Path, Operation: w.Operation}
		}
		out = append(out, writeFile(w))
	}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if path == "" {
			continue
		}
		file := value.Object(files[path])
		switch value.Str(file, "type") {
		case "add":
			w := record.FileWrite{Path: path, Operation: record.WriteCreate}
			w.Diff, w.LinesAdded = newFileDiff(value.Str(file, "content"))
			write(w)
		case "delete":
			out = append(out, deleteFile(path))
		case "update":
			w := record.FileWrite{Path: path, Operation: record.WriteEdit, Diff: value.Str(file, "unified_diff")}
			for line := range strings.Lines(w.Diff) {
				switch line[0] {
				case '+':
					w.LinesAdded++
				case '-':
					w.LinesDeleted++
				}
			}
			if to := value.Str(file, "move_path"); to != "" {
				out = append(out, moveFile(path, to))
				if w.Path = to; w.Diff == "" {
					continue
				}
			}
			write(w)
		}
	}
	return out
}

// newFileDiff is the unified diff that makes the content, and its lines.
func newFileDiff(content string) (diff string, lines int) {
	if content == "" {
		return "", 0
	}
	var b strings.Builder
	for line := range strings.Lines(content) {
		b.WriteString("+" + line)
		lines++
	}
	if !strings.HasSuffix(content, "\n") {
		b.WriteString("\n\\ No newline at end of file\n")
	}
	return fmt.Sprintf("@@ -0,0 +1,%d @@\n", lines) + b.String(), lines
}

func (d *decoder) mcpCall(id string, item session.Doc, at times) {
	name, canonical := mcpTool(value.Str(item, "server"), value.Str(item, "tool"))
	if canonical.MCP.ServerName == "" || canonical.MCP.ToolName == "" {
		d.note("an MCP call has no server or no tool")
		return
	}
	a := record.Action{ActionID: id, Name: name, Arguments: arguments(item["arguments"]), Canonical: canonical}
	result := value.Object(item["result"])
	a.Output = d.parts(result["content"])
	a.Errored, a.Error = failed(item)
	if result["isError"] == true {
		a.Errored = true
	}
	if e := value.Object(item["error"]); e != nil {
		message := value.Str(e, "message")
		a.Errored, a.Output = true, append(a.Output, d.parts(message)...)
		if isRefusal(message) {
			a.Error = &record.ErrorInfo{Code: declined}
		}
	}
	nested := strings.HasPrefix(id, nestedID)
	// The output of the model's own call is on another line, which does not
	// say that it is an error's.
	if text := a.OutputText(); a.Errored && !nested && id != "" && text != "" {
		if a.Error == nil {
			a.Error = &record.ErrorInfo{}
		}
		a.Error.Message = text
	}
	d.done(a, nested, at, record.ActionFacts{ResultKind: record.ResultText})
}

// mcpCallEnd reads the legacy mode's record of an MCP call, whose result is
// a Rust Result: {"Ok": …} or {"Err": "text"}.
func (d *decoder) mcpCallEnd(p session.Doc) {
	call, result := value.Object(p["invocation"]), value.Object(p["result"])
	item := session.Doc{"server": call["server"], "tool": call["tool"], "arguments": call["arguments"], "result": result["Ok"]}
	if message, ok := result["Err"].(string); ok {
		item["error"] = session.Doc{"message": message}
	}
	d.mcpCall(value.Str(p, "call_id"), item, times{})
}

// subagentActivity reads what became of a subagent. Only its start says
// what no other line of this file does: which thread the call spawned.
func (d *decoder) subagentActivity(id string, item session.Doc, at times) {
	if value.Str(item, "kind") != "started" {
		return
	}
	d.done(record.Action{ActionID: id, Name: toolSpawn, Output: []record.Part{}, Canonical: &record.Canonical{Type: record.KindSubagent,
		Subagent: &record.Subagent{TrajectoryID: value.Str(item, "agent_thread_id")}}},
		strings.HasPrefix(id, nestedID), at, record.ActionFacts{ResultKind: record.ResultTask})
}

// collabCall reads a call of an agent tool (protocol/src/items.rs
// CollabAgentTool). Of the tools without a kind it says nothing new.
func (d *decoder) collabCall(id string, item session.Doc, at times) {
	var agent string
	if ids := value.List(item["receiver_thread_ids"]); len(ids) > 0 {
		agent = textOf(ids[0])
	}
	a := record.Action{ActionID: id, Output: []record.Part{}}
	switch value.Str(item, "tool") {
	case "spawn_agent":
		a.Name = toolSpawn
		a.Canonical = &record.Canonical{Type: record.KindSubagent, Subagent: &record.Subagent{TrajectoryID: agent}}
	case "wait":
		a.Name, a.Canonical = toolWait, waitForAgents()
	case "close_agent":
		a.Name, a.Canonical = toolClose, stopAgent(agent)
	default:
		return
	}
	a.Errored, a.Error = failed(item)
	d.done(a, strings.HasPrefix(id, nestedID), at, record.ActionFacts{ResultKind: record.ResultTask})
}

// dynamicCall reads the item of a client's tool that a script called: no
// other line speaks of it.
func (d *decoder) dynamicCall(id string, item session.Doc, at times) {
	a := record.Action{ActionID: id, Name: value.Str(item, "tool"), Arguments: arguments(item["arguments"])}
	if a.Name == "" {
		d.note("a call has no name")
		return
	}
	a.Output = append(d.parts(item["content_items"]), d.parts(textOf(item["error"]))...)
	a.Errored, _ = failed(item)
	if item["success"] == false {
		a.Errored = true
	}
	d.done(a, true, at, record.ActionFacts{ResultKind: record.ResultText})
}

// imageView reads the item of view_image, which has the full path. To the
// model's own call it adds that path, and nothing when it has none.
func (d *decoder) imageView(id string, item session.Doc, at times) {
	path, nested := d.folder(value.Str(item, "path")), strings.HasPrefix(id, nestedID)
	if path == "" && !nested {
		return
	}
	d.done(record.Action{ActionID: id, Name: toolView, Arguments: textArguments("path", path), Output: []record.Part{}, Canonical: readFile(path)},
		nested, at, record.ActionFacts{ResultKind: record.ResultRead})
}

// The kinds of an Extension item (ext/items/src/lib.rs), by which the web
// search, the picture and the pause of a script are told apart. An item of
// type ImageGeneration is always a copy of what the provider ran.
const (
	extensionSearch = "web.search"
	extensionImage  = "image_gen.generation"
	extensionSleep  = "clock.sleep"
)

// extension reads an Extension item, the event of the same call in the
// legacy mode, or the WebSearch item that Codex's migration makes of that
// event. The model's own call has lines of its own.
func (d *decoder) extension(id, kind string, item session.Doc, at times) {
	a := record.Action{ActionID: id, Output: []record.Part{}}
	switch kind {
	case extensionSearch:
		results := value.List(item["results"])
		a.Name, a.Arguments = "web_search", value.Object(item["action"])
		a.Canonical, a.Output = webAction(a.Arguments), d.parts(hitsText(results))
		if c := a.Canonical; c != nil && c.WebFetch != nil && c.WebFetch.URL == "" && len(results) > 0 {
			// A page named by an earlier search: only its result has the address.
			c.WebFetch.URL = value.Str(value.Object(results[0]), "url")
		}
	case extensionImage:
		a.Name, a.Canonical, a.Output = "image_generation", imageGeneration(item), images(item)
		a.Errored, _ = failed(item)
		if why := value.Str(value.Object(item["failure"]), "type"); why != "" {
			a.Error = &record.ErrorInfo{Code: why}
		}
	case extensionSleep:
		a.Name, a.Arguments = "sleep", map[string]any{"duration_ms": value.Count(item["durationMs"])}
	default:
		d.note("the kind of the extension item is unknown")
		return
	}
	if strings.HasPrefix(id, nestedID) {
		d.done(a, true, at, record.ActionFacts{ResultKind: record.ResultText})
	}
}

// hitsText is what a web search found, or the page a script opened, in
// Codex's order: a paragraph to a hit, "title (address)" as Codex itself
// writes it and below it the snippet as one line. What a hit lacks is left
// out, and so is a hit with none of the three.
func hitsText(results []any) string {
	var hits []string
	for _, r := range results {
		hit := value.Object(r)
		text := func(key string) string { return strings.Join(strings.Fields(value.Str(hit, key)), " ") }
		head, address := text("title"), text("url")
		if head == "" {
			head = address
		} else if address != "" {
			head += " (" + address + ")"
		}
		if all := strings.TrimSpace(head + "\n" + text("snippet")); all != "" {
			hits = append(hits, all)
		}
	}
	return strings.Join(hits, "\n\n")
}

// textArguments are the arguments with a value, by name, nil without any.
func textArguments(pairs ...string) map[string]any {
	var out map[string]any
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			if out == nil {
				out = map[string]any{}
			}
			out[pairs[i]] = pairs[i+1]
		}
	}
	return out
}
