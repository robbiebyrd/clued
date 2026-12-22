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
