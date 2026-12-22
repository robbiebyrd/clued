package cli

import (
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
)

func TestWriteCallForMarksFileEditsWithoutFilesIncomplete(t *testing.T) {
	edit := func(agent string, files []agenthook.FileOp) *agenthook.Event {
		return &agenthook.Event{Agent: agent, Time: time.Time{}, Tool: &agenthook.Tool{Name: "apply_patch", Kind: agenthook.ToolFileEdit, Files: files}}
	}
	if !writeCallFor(edit("codex", nil)).FilesIncomplete {
		t.Error("a Codex file edit without files must be incomplete")
	}
	if writeCallFor(edit("claude-code", nil)).FilesIncomplete {
		t.Error("a Claude Code call without files is not a parse failure")
	}
	if writeCallFor(edit("codex", []agenthook.FileOp{{Path: "a", Op: agenthook.OpEdit}})).FilesIncomplete {
		t.Error("a Codex edit with files is complete")
	}
}
