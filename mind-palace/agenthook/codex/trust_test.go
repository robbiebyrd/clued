package codex_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

// The vectors are upstream's (install/install_test.go), pinned to Codex's
// serialization: compact, key-sorted JSON, no HTML escaping.
func TestDefinitionHashUpstreamVectors(t *testing.T) {
	sum := sha256.Sum256([]byte(`{"event_name":"pre_tool_use","hooks":[{"async":false,"command":"run <a> & \"b\"","timeout":30,"type":"command"}],"matcher":"Bash"}`))
	if got, want := codex.DefinitionHash("PreToolUse", "Bash", `run <a> & "b"`, 30), "sha256:"+hex.EncodeToString(sum[:]); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	sum = sha256.Sum256([]byte(`{"event_name":"stop","hooks":[{"async":false,"command":"cmd","timeout":600,"type":"command"}]}`))
	if got, want := codex.DefinitionHash("Stop", "ignored", "cmd", 0), "sha256:"+hex.EncodeToString(sum[:]); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	sum = sha256.Sum256([]byte(`{"event_name":"interrupt","hooks":[{"async":false,"command":"c","timeout":10,"type":"command"}]}`))
	if got, want := codex.DefinitionHash("Interrupt", "", "c", 10), "sha256:"+hex.EncodeToString(sum[:]); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// Codex ignores a matcher on Interrupt and the model-request events (README
// of session/agents/codex/testdata: matchers are honoured only for nine
// events), and SessionEnd and Interrupt default to a 1 s timeout, not 600.
func TestDefinitionHashMatcherAndDefaultsPerEvent(t *testing.T) {
	h := func(s string) string { x := sha256.Sum256([]byte(s)); return "sha256:" + hex.EncodeToString(x[:]) }
	for ev, label := range map[string]string{"Interrupt": "interrupt", "PreModelRequest": "pre_model_request", "PostModelRequest": "post_model_request"} {
		want := h(`{"event_name":"` + label + `","hooks":[{"async":false,"command":"c","timeout":5,"type":"command"}]}`)
		if got := codex.DefinitionHash(ev, "x", "c", 5); got != want {
			t.Errorf("%s keeps its matcher: %s", ev, got)
		}
	}
	for ev, label := range map[string]string{"SessionEnd": "session_end", "Interrupt": "interrupt"} {
		want := h(`{"event_name":"` + label + `","hooks":[{"async":false,"command":"c","timeout":1,"type":"command"}]}`)
		if got := codex.DefinitionHash(ev, "", "c", 0); got != want {
			t.Errorf("%s default timeout is not 1: %s", ev, got)
		}
	}
	want := h(`{"event_name":"session_start","hooks":[{"async":false,"command":"c","timeout":600,"type":"command"}],"matcher":"startup"}`)
	if got := codex.DefinitionHash("SessionStart", "startup", "c", 0); got != want {
		t.Errorf("SessionStart: %s", got)
	}
}

func TestDefinitionHashCoversContextLimit(t *testing.T) {
	plain := codex.DefinitionHash("SessionStart", "", "c", 10)
	if got := codex.DefinitionHashLimit("SessionStart", "", "c", 10, 0); got != plain {
		t.Errorf("limit 0 = %s, want the plain hash", got)
	}
	a, b := codex.DefinitionHashLimit("SessionStart", "", "c", 10, 2500), codex.DefinitionHashLimit("SessionStart", "", "c", 10, 2501)
	if a == plain || a == b {
		t.Errorf("the limit does not change the hash: %s %s %s", plain, a, b)
	}
	// The normalized handler of the recorded findings, with the limit.
	sum := sha256.Sum256([]byte(`{"event_name":"session_start","hooks":[{"additionalContextLimit":2500,"async":false,"command":"c","timeout":10,"type":"command"}]}`))
	if want := "sha256:" + hex.EncodeToString(sum[:]); a != want {
		t.Errorf("hash = %s, want %s", a, want)
	}
}
