package agenthook_test

import (
	"os"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/claudecode"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/codex"
)

func TestWarmRootOfRecordedCodexEvents(t *testing.T) {
	for name, want := range map[string]bool{
		"rec_user_prompt_submit": true, "rec_session_start": true, "rec_post_tool_use": true,
		"rec_stop": true, "rec_session_end": false, "rec_pre_tool_use": false,
	} {
		raw, err := os.ReadFile("codex/testdata/payloads/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		ev, err := codex.New().Decode(raw, time.Now())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		root, ok := agenthook.WarmRoot(ev)
		if ok != want || (ok && root != "/tmp/scratch/codex-scratch") {
			t.Errorf("%s: WarmRoot = %q, %v, want ok=%v", name, root, ok, want)
		}
	}
}

func TestWarmRootOfACwdChangedWithoutANewDirectoryIsNothing(t *testing.T) {
	raw, err := os.ReadFile("claudecode/testdata/payloads/cwd_changed_no_new_cwd.json")
	if err != nil {
		t.Fatal(err)
	}
	ev, err := claudecode.New().Decode(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if root, ok := agenthook.WarmRoot(ev); ok {
		t.Errorf("WarmRoot = %q, want none", root)
	}
}
