package codex

import (
	"net/url"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/value"
)

const (
	// deliveryCopy marks the reply that repeats, for the model, a message a
	// script sent (core/src/tools/code_mode).
	deliveryCopy = "codex:code-mode-delivery:v1:"
	// asyncDelivery marks a message to the user sent by a tool
	// (core/src/tools/handlers/send_message_to_user_async.rs). It is no
	// response_item.
	asyncDelivery = "async"
)

// responseItem reads what went to the model or came from it. These lines
// alone hold the text of the conversation, in both history modes.
func (d *decoder) responseItem(p session.Doc) {
	switch typ := value.Str(p, "type"); typ {
	case "message":
		d.message(p)
	case "agent_message":
		d.agentMessage(value.Str(p, "author"), p["content"])
	case "reasoning":
		// Raw text would be here only for some models, and then again in
		// the Reasoning item.
		var texts []any
		for _, s := range value.List(p["summary"]) {
			texts = append(texts, value.Object(s)["text"])
		}
		d.reasoning(true, texts...)
	case "function_call", "custom_tool_call", "tool_search_call", "local_shell_call":
		d.call(typ, p)
	case "function_call_output", "custom_tool_call_output", "tool_search_output":
		d.output(typ, p)
	case "web_search_call":
		d.hosted(value.Str(p, "id"), "web_search", value.Object(p["action"]), webAction(value.Object(p["action"])), []record.Part{})
	case "image_generation_call":
		d.hosted(value.Str(p, "id"), "image_generation", nil, imageGeneration(p), images(p))
	default:
		if !slices.Contains(quietItems, typ) {
			d.note("the type of the response item is unknown")
		}
	}
}

func (d *decoder) message(p session.Doc) {
	// The summary of a compaction is in its own record, and a copy in the
	// line it copies.
	if d.envelope["compaction_output"] == true || strings.HasPrefix(value.Str(d.envelope, "delivered_assistant_message"), deliveryCopy) {
		return
	}
	switch role := value.Str(p, "role"); role {
	case record.RoleAssistant:
		d.reply(p["content"])
	case "user", "developer", "system":
		d.input(role, p)
	default:
		d.note("the role of the message is unknown")
		d.input(role, p)
	}
}

// reply is a message of the agent to the user.
func (d *decoder) reply(content any) {
	if parts := d.parts(content); len(parts) > 0 {
		d.step(record.Step{Source: record.SourceAgent, Content: parts})
	}
}

// agentMessage is a message between agents. It is part of the conversation,
// but the user did not write it.
func (d *decoder) agentMessage(author string, content any) {
	if parts := d.parts(content); len(parts) > 0 {
		d.step(record.Step{Source: record.SourceSystem, Content: parts,
			Extensions: record.Extend(record.StepFacts{Author: author, Injected: &record.Injected{Kinds: []string{record.InjectedAgentMessage}}})})
	}
}

// reasoning is one step with the thoughts that have a text; a withheld one
// has none to show.
func (d *decoder) reasoning(summarized bool, texts ...any) {
	var parts []record.Part
	for _, t := range texts {
		if s, _ := t.(string); strings.TrimSpace(s) != "" {
			parts = append(parts, record.Part{Type: record.PartReasoning, Reasoning: &record.Reasoning{Text: s, Summarized: summarized}})
		}
	}
	if parts != nil {
		d.step(record.Step{Source: record.SourceAgent, Content: parts})
	}
}

// input reads a message to the model. One with the role user holds what the
// person wrote, what Codex added, or both: each run of parts of one sort is
// a step.
func (d *decoder) input(role string, p session.Doc) {
	content := listOf(p["content"])
	kinds := kindsOf(p, len(content))
	var step *record.Step
	var injected *record.Injected
	var seen map[string]bool // the kinds in injected
	for i, item := range content {
		part, ok := d.part(item)
		if !ok {
			continue
		}
		person := role == "user" && isPersons(kinds[i], part)
		if person && isMediaLabel(content, kinds, i) {
			continue
		}
		if step == nil || person != (step.Source == record.SourceUser) {
			step = &record.Step{Source: record.SourceUser}
			if !person {
				seen = map[string]bool{}
				injected = &record.Injected{Role: role}
				step.Source, step.Extensions = record.SourceSystem, record.Extend(record.StepFacts{Injected: injected})
			}
			d.Events = append(d.Events, record.Event{Step: step})
		}
		if person && mediaNotes[kinds[i]] != "" {
			if step.Extensions == nil {
				step.Extensions = record.Extend(record.StepFacts{})
			}
			step.Extensions.Clued.MediaNotes = append(step.Extensions.Clued.MediaNotes, len(step.Content))
		}
		step.Content = append(step.Content, part)
		if person {
			continue
		}
		if kind := injectedKind(kinds[i], part); !seen[kind] {
			seen[kind] = true
			injected.Kinds = append(injected.Kinds, kind)
		}
	}
}

// kindsOf are the kinds Codex gives the n parts of a message, "" for each
// when it gives none or not one for each, as in older versions.
func kindsOf(p session.Doc, n int) []string {
	out := make([]string, n)
	kinds := value.List(value.Object(p["internal_chat_message_metadata_passthrough"])["content_item_kinds"])
	if len(kinds) == n {
		for i, k := range kinds {
			out[i], _ = k.(string)
		}
	}
	return out
}

// mediaNotes are the kinds of the notes Codex puts in the place of a person's
// picture or sound (core/src/context/contextual_user_message.rs), each with
// what the note stands for.
var mediaNotes = map[string]string{
	"images.preparation_error": record.PartImage, "images.unsupported": record.PartImage, "images.unavailable": record.PartImage,
	"audio.unsupported": record.PartAudio,
}

func unlabelled(kind string) bool { return kind == "" || kind == "unknown" }

// isPersons reports whether a part of a user message is the person's.
func isPersons(kind string, part record.Part) bool {
	if unlabelled(kind) {
		return part.Text == nil || markedKind(*part.Text) == ""
	}
	// A goal is the user's, but the text around it is Codex's own
	// (core/src/context/user_goal.rs).
	if kind == "user.goal" || strings.HasPrefix(kind, "user.goal.") {
		return false
	}
	return strings.HasPrefix(kind, "user.") || mediaNotes[kind] != ""
}

// injectedKind is the kind of a part Codex added. It is never "": a reader
// tells by the kinds that the text is not to be shown as the role's.
func injectedKind(kind string, part record.Part) string {
	if !unlabelled(kind) {
		return kind
	}
	if part.Text != nil {
		if k := markedKind(*part.Text); k != "" {
			return k
		}
	}
	return "unlabelled"
}

// markers are the texts Codex itself knows its own parts by where they have
// no kind (CONTEXTUAL_USER_FRAGMENT_MATCHERS in
// core/src/context/contextual_user_message.rs), each with the kind a newer
// version gives such a part.
var markers = []struct{ start, end, kind string }{
	{"# AGENTS.md instructions", "</INSTRUCTIONS>", "agents_md.instructions"},
	{"<user_instructions>", "</user_instructions>", "agents_md.instructions"},
	{"<environment_context>", "</environment_context>", "environments.environment_context"},
	{"<agent_message_board_notification>", "</agent_message_board_notification>", "agent_message_board.notification"},
	{"<skill>", "</skill>", "skills.instructions"},
	{"<user_shell_command>", "</user_shell_command>", "shell.user_command"},
	{"<turn_aborted>", "</turn_aborted>", "generic.turn_aborted"},
	{"<subagent_notification>", "</subagent_notification>", "multi_agent.subagent_notification"},
	{"<codex_internal_context ", "</codex_internal_context>", "internal_context"},
	{"<goal_context>", "</goal_context>", "goal.internal_context"},
	{"<recommended_plugins>", "</recommended_plugins>", "plugins.recommendations"},
	{"<hook_prompt ", "</hook_prompt>", "hooks.prompt"},
	{"Warning: The maximum number of unified exec processes you can keep open is", "", "generic.warning"},
	{"Warning: apply_patch was requested via ", "Use the apply_patch tool instead of exec_command.", "generic.warning"},
	{"Warning: Your account was flagged for potentially high-risk cyber activity", "", "generic.warning"},
}

// markedKind is the kind of a text Codex wrote, "" for any other.
func markedKind(text string) string {
	text = strings.TrimSpace(text)
	for _, m := range markers {
		if strings.HasPrefix(text, m.start) && strings.HasSuffix(text, m.end) {
			return m.kind
		}
	}
	// core/src/context/world_state/additional_context.rs
	if rest, ok := strings.CutPrefix(text, "<external_"); ok {
		if key, _, closed := strings.Cut(rest, ">"); closed && strings.HasSuffix(rest, "</external_"+key+">") {
			return "additional_context"
		}
	}
	return ""
}

// isMediaLabel reports whether part i is a tag Codex puts around a picture
// or sound of the person's message (protocol/src/models.rs image_open_tag_text).
// The tags stay when a note takes the place of the picture.
func isMediaLabel(content []any, kinds []string, i int) bool {
	text := value.Str(value.Object(content[i]), "text")
	media := func(i int) string { // the tag for the picture or sound at i
		if i < 0 || i >= len(content) {
			return ""
		}
		if tag := mediaNotes[kinds[i]]; tag != "" {
			return tag
		}
		return mediaTypes[value.Str(value.Object(content[i]), "type")]
	}
	if tag := media(i + 1); tag != "" &&
		(text == "<"+tag+">" || strings.HasPrefix(text, "<"+tag+" name=") && strings.HasSuffix(text, ">")) {
		return true
	}
	tag := media(i - 1)
	return tag != "" && text == "</"+tag+">"
}

// listOf is a content as a list: a plain text is one text part.
func listOf(content any) []any {
	if text, ok := content.(string); ok {
		return []any{session.Doc{"type": "text", "text": text}}
	}
	return value.List(content)
}

// parts are the readable parts of a content or an output, never nil.
func (d *decoder) parts(content any) []record.Part {
	out := []record.Part{}
	for _, item := range listOf(content) {
		if p, ok := d.part(item); ok {
			out = append(out, p)
		}
	}
	return out
}

// mediaTypes are the parts that hold a picture or a sound: of a message or
// an output, of a DynamicToolCall, and of an MCP result.
var mediaTypes = map[string]string{
	"input_image": record.PartImage, "inputImage": record.PartImage, "image": record.PartImage,
	"input_audio": record.PartAudio, "inputAudio": record.PartAudio, "audio": record.PartAudio,
}

// part is one part of a content; ok is false when there is nothing in it.
// What has no text and is no media keeps only its type.
func (d *decoder) part(item any) (part record.Part, ok bool) {
	p := value.Object(item)
	if p == nil {
		d.note("a part of the content is not an object")
		return part, false
	}
	if text, is := p["text"].(string); is {
		return record.TextPart(text), text != ""
	}
	typ := value.Str(p, "type")
	if kind := mediaTypes[typ]; kind != "" {
		return mediaPart(kind, p), true
	}
	data := map[string]any{"type": typ}
	switch typ {
	case "encrypted_content":
	case "resource", "resource_link": // MCP; a blob is left out
		resource := p
		if typ == "resource" {
			resource = value.Object(p["resource"])
		}
		if text := value.Str(resource, "text"); text != "" {
			return record.TextPart(text), true
		}
		if uri := value.Str(resource, "uri"); uri != "" && !isDataURL(uri) {
			data["uri"] = uri
		}
	default:
		d.note("the type of a part of the content is unknown")
		if typ == "" {
			return part, false
		}
	}
	return record.Part{Type: record.PartData, Data: data}, true
}

// mediaPart names a picture or sound, which is an address, the bytes in a
// data: address or, in an MCP result, the bytes themselves.
func mediaPart(kind string, p session.Doc) record.Part {
	source := session.Doc{"media_type": p["mimeType"], "data": p["data"]}
	if address := firstText(value.Str(p, kind+"_url"), value.Str(p, kind+"Url")); address != "" {
		source = session.Doc{"url": address}
		if isDataURL(address) {
			source = dataURL(address)
		}
	}
	if m := value.Media(source, kind); m != nil {
		return record.Part{Type: kind, Source: m}
	}
	return record.Part{Type: record.PartData, Data: map[string]any{"type": kind}}
}

func isDataURL(address string) bool {
	scheme, _, found := strings.Cut(strings.TrimSpace(address), ":")
	return found && strings.EqualFold(scheme, "data")
}

// dataURL is a data: address as the source of a media.
func dataURL(address string) session.Doc {
	_, rest, _ := strings.Cut(address, ":")
	head, data, _ := strings.Cut(rest, ",")
	mediaType, _, _ := strings.Cut(head, ";")
	source := session.Doc{"media_type": strings.TrimSpace(mediaType), "data": data}
	if !strings.HasSuffix(strings.ToLower(head), ";base64") {
		if text, err := url.PathUnescape(data); err == nil {
			data = text
		}
		source["type"], source["data"] = "text", data
	}
	return source
}
