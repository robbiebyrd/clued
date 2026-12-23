package codex

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	hook "github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

// The names of Codex's own tools that more than one line speaks of.
const (
	toolCommand = "exec_command"
	toolPatch   = "apply_patch"
	toolSpawn   = "spawn_agent"
	toolWait    = "wait_agent"
	toolClose   = "close_agent"
	toolView    = "view_image"
)

// call reads a call of the model's. Its result is on a later line.
func (d *decoder) call(typ string, p session.Doc) {
	a := record.Action{ActionID: d.idOf(value.Str(p, "call_id"))}
	switch typ {
	case "local_shell_call":
		do := value.Object(p["action"])
		a.Name, a.Arguments = "local_shell", do
		a.Canonical = d.shellCommand(do["command"], value.Str(do, "working_directory"))
	case "tool_search_call":
		a.Name, a.Arguments = "tool_search", arguments(p["arguments"])
		a.Canonical = &record.Canonical{Type: record.KindResourceDiscovery,
			ResourceDiscovery: &record.ResourceDiscovery{Query: value.Str(a.Arguments, "query"), Types: []string{"tool"}}}
	case "custom_tool_call":
		a.Name, a.Arguments = value.Str(p, "name"), arguments(p["input"])
		a.Canonical = d.canonicalCall(a.Name, a.Arguments)
	default:
		a.Name, a.Arguments = value.Str(p, "name"), arguments(p["arguments"])
		if server, tool, ok := mcpName(value.Str(p, "namespace"), a.Name); ok {
			a.Name, a.Canonical = mcpTool(server, tool)
		} else {
			a.Canonical = d.canonicalCall(a.Name, a.Arguments)
		}
	}
	if a.Name == "" {
		d.note("a call has no name")
		return
	}
	d.commandFolder(a.Canonical)
	d.action(a)
}

// hosted reads a call that the model's provider ran itself: no other line
// has its result.
func (d *decoder) hosted(id, name string, args map[string]any, c *record.Canonical, output []record.Part) {
	d.action(record.Action{ActionID: d.idOf(id), Name: name, Arguments: args, Canonical: c, Output: output, Extensions: resultOf(record.ResultText)})
}

func (d *decoder) idOf(id string) string {
	if id == "" {
		return record.MadeUpID(d.seq, 0)
	}
	return id
}

// resultOf are the facts of a result with nothing beside its output to say.
func resultOf(kind string) *record.Extensions[record.ActionFacts] {
	return record.Extend(record.ActionFacts{ResultKind: kind})
}

// commandFolder makes the folder of a command the line's own, when it is a
// whole path.
func (d *decoder) commandFolder(c *record.Canonical) {
	if c != nil && c.ShellCommand != nil && path.IsAbs(c.ShellCommand.Cwd) {
		d.Cwd = c.ShellCommand.Cwd
	}
}

// arguments are those of a call: an object, the JSON text of one, or the
// free text of a custom tool, which is then its "input".
func arguments(v any) map[string]any {
	if v == nil || v == "" {
		return nil
	}
	if o := value.Object(v); o != nil {
		return o
	}
	if text, ok := v.(string); ok {
		var o map[string]any
		if json.Unmarshal([]byte(text), &o) == nil && o != nil {
			return o
		}
	}
	return map[string]any{"input": v}
}

// mcpName takes the server and the tool from the name of an MCP tool, which
// is in two fields or, from older versions, in one.
func mcpName(namespace, name string) (server, tool string, ok bool) {
	if namespace != "" {
		server, ok = strings.CutPrefix(namespace, "mcp__")
		server, tool = strings.TrimSuffix(server, "__"), name
	} else if rest, is := strings.CutPrefix(name, "mcp__"); is {
		server, tool, ok = strings.Cut(rest, "__")
	}
	return server, tool, ok && server != "" && tool != ""
}

// mcpTool is the name of an MCP server's tool, as hooks report it, and what
// a call of it does.
func mcpTool(server, tool string) (string, *record.Canonical) {
	return "mcp__" + server + "__" + tool, &record.Canonical{Type: record.KindMCPTool, MCP: &record.MCP{ServerName: server, ToolName: tool}}
}

// canonicalCall is what a call of one of Codex's own tools does, nil for a
// tool no reader tells apart. The arguments are those of the handlers in
// core/src/tools/handlers.
func (d *decoder) canonicalCall(tool string, args session.Doc) *record.Canonical {
	switch tool {
	case "exec":
		return &record.Canonical{Type: record.KindScriptExec, ScriptExec: &record.ScriptExec{Language: "javascript"}}
	case toolCommand, "shell", "shell_command", "container.exec": // all but the first of older versions
		command := args["cmd"]
		if command == nil {
			command = args["command"]
		}
		return d.shellCommand(command, value.Str(args, "workdir"))
	case toolPatch:
		ops, _ := hook.ParsePatch(value.Str(args, "input")) // what parsed is kept
		return several(patched(ops))
	case toolView:
		// As the model wrote it, often relative; the item has the full path.
		if file := d.folder(value.Str(args, "path")); file != "" {
			return readFile(file)
		}
	case toolSpawn:
		return &record.Canonical{Type: record.KindSubagent, Reason: value.Str(args, "task_name"), Subagent: &record.Subagent{}}
	case toolWait:
		return waitForAgents()
	case toolClose:
		return stopAgent(value.Str(args, "target"))
	case "write_stdin":
		send := &record.ShellSendInput{Input: value.Str(args, "chars")}
		if id, ok := value.Number(args["session_id"]); ok {
			send.TaskID = strconv.Itoa(id)
		}
		return &record.Canonical{Type: record.KindShellSendInput, ShellSendInput: send}
	case "request_user_input":
		return &record.Canonical{Type: record.KindElicitation, Elicitation: elicitation(value.List(args["questions"]))}
	}
	return nil
}

func waitForAgents() *record.Canonical {
	return &record.Canonical{Type: record.KindMessageRead, MessageRead: &record.MessageRead{Wait: true}}
}

func stopAgent(id string) *record.Canonical {
	return &record.Canonical{Type: record.KindTaskStop, TaskStop: &record.TaskStop{TaskID: id}}
}

// elicitation joins the questions; choices belong to a single one only.
func elicitation(questions []any) *record.Elicitation {
	e := &record.Elicitation{}
	var texts []string
	for _, q := range questions {
		question := value.Object(q)
		if text := value.Str(question, "question"); text != "" {
			texts = append(texts, text)
		}
		if len(questions) != 1 {
			continue
		}
		for _, o := range value.List(question["options"]) {
			if label := value.Str(value.Object(o), "label"); label != "" {
				e.Choices = append(e.Choices, label)
			}
		}
	}
	e.Question = strings.Join(texts, "\n")
	return e
}

// webAction is what a web search did: WebSearchAction of
// protocol/src/models.rs or, for a script's, of ext/items/src/web_search.rs,
// which writes the types in another case. The action has no address for a
// page that is known only as a result of an earlier search; extension takes
// it from the item's result. Of any other action, nil, Codex does not say
// what it was.
func webAction(do session.Doc) *record.Canonical {
	switch value.Str(do, "type") {
	case "search":
	case "open_page", "openPage", "find_in_page", "findInPage":
		return &record.Canonical{Type: record.KindWebFetch, WebFetch: &record.WebFetch{URL: value.Str(do, "url")}}
	default:
		return nil
	}
	query := value.Str(do, "query")
	if query == "" {
		var queries []string
		for _, q := range value.List(do["queries"]) {
			if s, _ := q.(string); s != "" {
				queries = append(queries, s)
			}
		}
		query = strings.Join(queries, "\n")
	}
	return &record.Canonical{Type: record.KindSearch, Search: &record.Search{Query: query, Source: "web"}}
}

func imageGeneration(p session.Doc) *record.Canonical {
	return &record.Canonical{Type: record.KindGenerateMedia,
		GenerateMedia: &record.GenerateMedia{Modality: record.PartImage,
			Prompt: firstText(value.Str(p, "revised_prompt"), value.Str(p, "revisedPrompt"))}}
}

// images is the picture of an image generation: its bytes are the result,
// or Codex keeps it as a file of its own.
func images(p session.Doc) []record.Part {
	if data := value.Str(p, "result"); data != "" {
		return []record.Part{mediaPart(record.PartImage, session.Doc{"mimeType": "image/png", "data": data})}
	}
	if value.Str(p, "fileId") != "" {
		return []record.Part{mediaPart(record.PartImage, nil)}
	}
	return []record.Part{}
}

// shellCommand is a command given as its arguments or as one text.
func (d *decoder) shellCommand(command any, cwd string) *record.Canonical {
	c := &record.ShellCommand{Cwd: d.folder(cwd)}
	if text, ok := command.(string); ok {
		c.Command = text
	} else {
		var argv []string
		for _, a := range value.List(command) {
			s, ok := a.(string)
			if !ok { // shown as it is, or the command would be another one
				d.note("an argument of a command is not a text")
				odd, _ := json.Marshal(a)
				s = string(odd)
			}
			argv = append(argv, s)
		}
		c.Command = commandText(argv)
	}
	return &record.Canonical{Type: record.KindShellCommand, ShellCommand: c}
}

// commandText is argv as a person would type it: the script of a shell that
// runs one, without the shell, or else the arguments, quoted. The shell is
// taken off only where Codex itself puts it (core/src/shell.rs): anything
// else before the script can change what runs.
func commandText(argv []string) string {
	if n := len(argv); n >= 3 {
		shell := strings.ToLower(argv[0][strings.LastIndexAny(argv[0], `/\`)+1:])
		flags, script := argv[1:n-1], argv[n-1]
		switch strings.TrimSuffix(shell, ".exe") {
		case "cmd":
			if n == 3 && strings.EqualFold(flags[0], "/c") {
				return script
			}
		case "powershell", "pwsh":
			last := len(flags) - 1
			unknown := func(flag string) bool { return !slices.Contains(powershellSwitches, strings.ToLower(flag)) }
			if strings.EqualFold(flags[last], "-Command") && !slices.ContainsFunc(flags[:last], unknown) {
				return script
			}
		}
	}
	return hook.CommandString(argv)
}

// powershellSwitches change nothing about the script and take no value.
var powershellSwitches = []string{"-noprofile", "-nologo", "-noninteractive"}

// folder is a folder or a file as a plain path, "" when it cannot be read.
func (d *decoder) folder(address string) string {
	p, ok := plainPath(address)
	if !ok || strings.ContainsRune(p, 0) {
		d.note("a folder cannot be read")
		return ""
	}
	return p
}

// opaquePath begins the address of a path that has none of its own.
const opaquePath = "file:///%00/bad/path/"

// plainPath reads a path that Codex may write as a file: address
// (utils/path-uri), where a Windows drive has a slash before it.
func plainPath(address string) (string, bool) {
	if text, ok := strings.CutPrefix(address, opaquePath); ok {
		return decodedPath(text)
	}
	if !strings.HasPrefix(address, "file://") {
		return address, true
	}
	u, err := url.Parse(address)
	if err != nil {
		return strings.TrimPrefix(address, "file://"), true
	}
	if len(u.Path) > 2 && u.Path[0] == '/' && u.Path[2] == ':' {
		return u.Path[1:], true
	}
	if u.Host != "" && u.Host != "localhost" {
		return "//" + u.Host + u.Path, true
	}
	return u.Path, true
}

// decodedPath is the path in an opaque address: the bytes of a Unix path, or
// the UTF-16 of a Windows one, whose second byte is 0.
func decodedPath(text string) (string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return "", false
	}
	if len(raw) < 2 || raw[0] == '/' || raw[1] != 0 {
		return strings.ToValidUTF8(string(raw), "\uFFFD"), true
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return string(utf16.Decode(units)), true
}

// patched is what each operation of a patch does. The patch has no line
// numbers, so there is no diff. An operation that lacks a path is left out.
func patched(ops []agenthook.FileOp) []record.Canonical {
	var out []record.Canonical
	for _, op := range ops {
		if op.Path == "" || op.Op == agenthook.OpMove && op.From == "" {
			continue
		}
		switch op.Op {
		case agenthook.OpWrite:
			out = append(out, writeFile(record.FileWrite{Path: op.Path, Operation: record.WriteCreate}))
		case agenthook.OpEdit:
			out = append(out, writeFile(record.FileWrite{Path: op.Path, Operation: record.WriteEdit}))
		case agenthook.OpDelete:
			out = append(out, deleteFile(op.Path))
		case agenthook.OpMove:
			out = append(out, moveFile(op.From, op.Path))
			if len(op.Hunks) > 0 {
				out = append(out, writeFile(record.FileWrite{Path: op.Path, Operation: record.WriteEdit}))
			}
		}
	}
	return out
}

func writeFile(w record.FileWrite) record.Canonical {
	return record.Canonical{Type: record.KindFileWrite, FileWrite: &w}
}

func readFile(path string) *record.Canonical {
	return &record.Canonical{Type: record.KindFileRead, FileRead: &record.FileRead{Path: path}}
}

func deleteFile(path string) record.Canonical {
	return record.Canonical{Type: record.KindFileDelete, FileDelete: &record.FileDelete{Path: path}}
}

func moveFile(from, to string) record.Canonical {
	return record.Canonical{Type: record.KindFileMove, FileMove: &record.FileMove{Source: from, Destination: to}}
}

// several is one call that does all of the actions. A patch that cannot be
// read is a write of an unknown file.
func several(actions []record.Canonical) *record.Canonical {
	switch len(actions) {
	case 0:
		c := writeFile(record.FileWrite{})
		return &c
	case 1:
		return &actions[0]
	}
	return &record.Canonical{Type: record.KindMulti, Multi: &record.Multi{Actions: actions}}
}

// output reads the result of a call on an earlier line.
func (d *decoder) output(typ string, p session.Doc) {
	parts := d.parts(p["output"])
	if typ == "tool_search_output" {
		parts = foundTools(p["tools"])
	}
	id := value.Str(p, "call_id")
	if id == "" && typ != "tool_search_output" {
		// A hook, the token budget or an approved plan writes such an
		// output for the model (core/src/hook_runtime.rs).
		if len(parts) > 0 {
			kind := strings.Trim(value.Str(p, "namespace")+"."+value.Str(p, "name"), ".")
			d.step(record.Step{Source: record.SourceSystem, Content: parts, Extensions: record.Extend(record.StepFacts{
				Injected: &record.Injected{Kinds: []string{firstText(kind, typ)}}})})
		}
		return
	}
	a := record.Action{ActionID: d.idOf(id), Output: parts}
	facts := record.ActionFacts{ResultKind: record.ResultText}
	text := a.OutputText()
	head := readHead(text)
	a.Errored = head.failed || head.exitCode != nil && *head.exitCode != 0
	facts.Interrupted = head.interrupted
	if head.running {
		facts.Status = record.StatusRunning
	}
	if _, plain := p["output"].(string); isRefusedOutput(text, plain) {
		a.Errored, a.Error = true, &record.ErrorInfo{Code: declined}
	}
	// apply_patch has such a head too, but it is a custom tool.
	if typ == "function_call_output" && head.command {
		facts.ResultKind = record.ResultBash
		if head.body != text {
			facts.Stdout = &head.body
		}
		if head.exitCode != nil {
			a.Canonical = &record.Canonical{Type: record.KindShellCommand, ShellCommand: &record.ShellCommand{ExitCode: head.exitCode}}
		}
	}
	a.Extensions = record.Extend(facts)
	d.action(a)
}

// foundTools names the tools a search found, without their definitions.
func foundTools(tools any) []record.Part {
	names := []any{}
	for _, t := range value.List(tools) {
		if name := value.Str(value.Object(t), "name"); name != "" {
			names = append(names, name)
		}
	}
	return []record.Part{{Type: record.PartData, Data: map[string]any{"type": "tools", "names": names}}}
}

// head is what Codex writes before the output of a tool.
type head struct {
	command     bool // it ran a command
	exitCode    *int
	failed      bool
	interrupted bool
	running     bool // it had not ended
	body        string
}

// headLine are the lines of a head but the exit code: ExecCommandToolOutput
// in core/src/tools/context.rs and format_exec_output_for_model in
// core/src/tools/mod.rs.
var (
	headLine = regexp.MustCompile(`^(?:Chunk ID: |Wall time:? |Process running with session ID |Original token count: |Total output lines: |Script (?:completed|failed|terminated|running))`)
	exitLine = regexp.MustCompile(`^(?:Process exited with code|Exit code:) (-?\d{1,10})$`)
	aborted  = regexp.MustCompile(`^(?:aborted by user after [\d.]+s|Wall time: [\d.]+ seconds\naborted by user)$`)
)

func readHead(text string) head {
	h := head{body: text, failed: isFailure(text)}
	if aborted.MatchString(strings.TrimSpace(text)) {
		h.interrupted, h.failed = true, true
		return h
	}
	if code, output, ok := structured(text); ok {
		return head{command: true, exitCode: &code, body: output}
	}
	read, rest := head{body: text}, text
	for {
		line, after, found := strings.Cut(rest, "\n")
		if line == "Output:" {
			read.body = after
			return read
		}
		if m := exitLine.FindStringSubmatch(line); m != nil {
			if code, err := strconv.Atoi(m[1]); err == nil {
				read.exitCode, read.command = &code, true
			}
		} else if !headLine.MatchString(line) {
			return h
		}
		switch {
		case strings.HasPrefix(line, "Chunk ID: "):
			read.command = true
		case strings.HasPrefix(line, "Process running"):
			read.command, read.running = true, true
		case strings.HasPrefix(line, "Script running"):
			read.running = true
		case line == "Script failed":
			read.failed = true
		case line == "Script terminated":
			read.interrupted = true
		}
		if !found {
			return h
		}
		rest = after
	}
}

// structured reads the output that shell and apply_patch have in older
// versions: format_exec_output_for_model_structured in core/src/tools/mod.rs
// at 0.100.0.
func structured(text string) (exitCode int, output string, ok bool) {
	if !strings.HasPrefix(text, `{"output":`) {
		return 0, "", false
	}
	var result struct {
		Output   *string `json:"output"`
		Metadata struct {
			ExitCode *int32 `json:"exit_code"`
		} `json:"metadata"`
	}
	if json.Unmarshal([]byte(text), &result) != nil || result.Output == nil || result.Metadata.ExitCode == nil {
		return 0, "", false
	}
	return int(*result.Metadata.ExitCode), *result.Output, true
}

// failures are how the output of a call begins that Codex could not run.
var failures = []string{
	"unsupported call: ", "unsupported custom tool call: ", "aborted before ", // core/src/tools/registry.rs, parallel.rs
	"failed to parse function arguments: ", "exec_command failed: ", "write_stdin failed: ", // core/src/tools/handlers
	"apply_patch verification failed: ", "failed to parse apply_patch: ", "execution error: ", // apply_patch.rs, core/src/tools/events.rs
}

func isFailure(text string) bool { return hasAnyPrefix(text, failures) }

func hasAnyPrefix(text string, starts []string) bool {
	text = strings.TrimSpace(text)
	for _, s := range starts {
		if strings.HasPrefix(text, s) {
			return true
		}
	}
	return false
}
