package enrichers

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	capture "github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// HidePrivate makes the activity of a line, a document of Store.Activities,
// what it is of the line without its private spans; whole is the same line as
// it is stored. The enrichers read a line as it is, and what they take from it (a
// file's name, the message of a commit, the start of a script) no longer shows
// that it stood inside a span. The activity of a line without an opening tag
// stays as it is.
//
// The texts of the activity change, and of its result those that a timeline
// shows (query.Activity.Result has no others). What the line is known by stays:
// the tool, the ids, how the call ended and, of a command, its summary, which has
// numbers alone.
//
// A tag written with escapes is read where it stands (redact.PrivateTag). One that
// shows only in what is made of the line, as when a letter of its word is an
// escape too, is a span of which nobody knows where it runs: all texts of such an
// activity are blanked.
//
// The secrets of the line are masked with r, nil for the built-in rules, before
// the texts are taken from it: a text is the start, a line or the file's name of
// a longer one, and no rule knows a secret by such a part. The rules read the line
// with its spans too (redact.Redactor.Public): what a span leaves of a secret is
// such a part as well.
func HidePrivate(activity, whole session.Doc, r *capture.Redactor) {
	stored := activity.Map("enrichments")
	a, d := stored.Map(ActivityKindName), stored.Map(ToolResultDetailName)
	if d["tool"] == ResultBash {
		d = nil
	}
	var (
		line  any
		found bool
	)
	if hasText(a, activityTexts) || hasText(d, resultDetailTexts) {
		line, found = capture.OrBuiltin(r).Public(whole["line"])
	} else { // no part of a secret shows
		line, found = capture.WithoutPrivate(whole["line"])
	}
	unknown := false
	if found {
		r := agentline.OfDoc(session.Doc{"agent": whole["agent"], "seq": whole["seq"], "line": line})
		unknown = decodesPrivate(r)
		readAnew(a, d, r, isClaudeCode(whole))
	}
	// The words of the user and the agent are decoded by nobody: a tag in them
	// stands where the readers of an activity look for it themselves.
	switch a["kind"] {
	case ActivityUser, ActivityResponse, ActivityThinking:
	default:
		unknown = unknown || spellsPrivate(a, activityTexts)
	}
	if unknown || spellsPrivate(d, resultDetailTexts) {
		blank(a, activityTexts)
		blank(d, resultDetailTexts)
	}
	if capture.SpellsPrivate(a["label"]) {
		delete(a, "label")
	}
}

// The fields of the two enrichments that hold a text of the line. The label,
// which is the name of a tool or the kind, says what the line is known by.
var (
	activityTexts     = []string{"detail", "files", "author"}
	resultDetailTexts = []string{"summary", "file_path", "description", "keys"}
)

// readAnew sets the texts of an activity a and of its result d, nil for none, to
// those of the record.
func readAnew(a, d session.Doc, r agentline.Record, claudeCode bool) {
	if a != nil {
		public := classifyActivity(r)
		if public.Kind != ActivityOther { // else nothing is left that says what it was
			a["kind"], a["label"] = public.Kind, public.Label
		}
		a["detail"], a["files"], a["author"] = public.Detail, public.Files, public.Author
	}
	if d != nil {
		var public ToolResultDetail
		if result := resultOf(r); result != nil {
			public = summarizeResult(result, claudeCode)
		}
		d["summary"], d["file_path"], d["description"], d["keys"] = public.Summary, public.FilePath, public.Description, public.Keys
	}
}

// decodesPrivate reports whether the record of a line without private spans has
// an opening tag all the same: the adapter decoded a string, or put two together.
func decodesPrivate(r agentline.Record) bool {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	return enc.Encode(r) != nil || capture.SpellsPrivate(b.String())
}

func spellsPrivate(d session.Doc, fields []string) bool {
	return slices.ContainsFunc(fields, func(name string) bool {
		if list, ok := d[name].([]string); ok {
			return slices.ContainsFunc(list, func(s string) bool { return capture.SpellsPrivate(s) })
		}
		return capture.SpellsPrivate(d[name])
	})
}

// hasText reports whether one of the fields of d is there and not empty.
func hasText(d session.Doc, fields []string) bool {
	return slices.ContainsFunc(fields, func(name string) bool { return d[name] != nil && d[name] != "" })
}

func blank(d session.Doc, fields []string) {
	for _, name := range fields {
		delete(d, name)
	}
}
