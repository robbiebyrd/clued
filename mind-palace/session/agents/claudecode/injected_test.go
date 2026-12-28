package claudecode_test

import (
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/agentline"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
)

// Claude Code writes the end of a background task into the conversation as
// a user turn, marked by promptSource "system" and an origin of kind
// "task-notification" rather than isMeta. It is the harness's, not the
// user's: injected, and no prompt to embed. A prompt with an origin of kind
// "human" stays a prompt.
func TestATaskNotificationIsInjectedAndAHumanPromptIsNot(t *testing.T) {
	byName := map[string]fixtureLine{}
	for _, l := range fixture(t) {
		byName[l.name] = l
	}
	for name, injected := range map[string]bool{
		"task-notification":                 true,
		"task-notification-by-origin-alone": true,
		"prompt-typed-with-origin":          false,
	} {
		l, ok := byName[name]
		if !ok {
			t.Fatalf("no fixture line %q", name)
		}
		r := agentline.Decode("", l.seq, l.line)
		if len(r.Events) != 1 || r.Events[0].Step == nil {
			t.Fatalf("%s: events = %+v, want one step", name, r.Events)
		}
		step := r.Events[0].Step
		in := step.Extensions.Facts().Injected
		if injected {
			if in == nil || in.Role != "user" || step.Source != record.SourceSystem {
				t.Errorf("%s: injected = %+v, source = %q; want the harness's, written as the user", name, in, step.Source)
			}
		} else if in != nil || step.Source != record.SourceUser {
			t.Errorf("%s: injected = %+v, source = %q; want the user's own prompt", name, in, step.Source)
		}
		if _, ok := enrichers.EmbedText(stored(l.seq, l.line)); ok == injected {
			t.Errorf("%s: embedded = %v, want %v", name, ok, !injected)
		}
	}
}
