package enrichers

import (
	"context"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// The activity of a Codex call whose arguments, JSON in a string, have a private
// span with escaped tags is made of the rest of the call. A tag that shows only
// after decoding, because its word has an escape, blanks the texts.
func TestHidePrivateWithEscapedTags(t *testing.T) {
	for arguments, want := range map[string]string{
		`{"cmd":"echo shown1 \u003cprivate\u003ehidden\u003c/private\u003e shown2"}`:                                "echo shown1 shown2",
		`{"cmd":"echo shown1 \u003c\u0070rivate\u003ehidden\u003c/private\u003e shown2"}`:                           "",
		`{"cmd":"echo \u003cprivate\u003ehidden\u003c/private\u003e \u003c\u0070rivate\u003ehidden"}`:               "",
		`{"cmd":"echo shown1 \u003cprivate\u003ehidden\u003c/private\u003e", "x":"\u003c\u0070rivate\u003ehidden"}`: "",
	} {
		whole := session.Doc{"agent": session.AgentCodex, "seq": 1, "line": map[string]any{"type": "response_item", "payload": map[string]any{
			"type": "function_call", "call_id": "c1", "name": "exec_command", "arguments": arguments}}}
		a, err := ActivityKind.Enrich(context.Background(), whole, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := a.(ActivityKindResult)
		stored := session.Doc{"kind": r.Kind, "label": r.Label, "detail": r.Detail}
		HidePrivate(session.Doc{"enrichments": session.Doc{ActivityKindName: stored}}, whole, nil)
		if got, _ := stored["detail"].(string); got != want || stored["label"] != "exec_command" {
			t.Errorf("%s: %v, want the detail %q", arguments, stored, want)
		}
	}
}
