package redact_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// By name the file system is asked for the patterns only, whose links still count.
func TestByNameAsksForThePatternsOnly(t *testing.T) {
	real, link := linked(t)
	defer realpath.Replace(func(dir string) (string, error) {
		if strings.Contains(dir, "client-a") || strings.Contains(dir, "server") {
			t.Errorf("the file system is asked for %s", dir)
		}
		return filepath.EvalSymlinks(dir)
	})()
	st, _ := excluding(t, []string{link + "/client-*"}, redact.LocalFolders())
	rule, byName := redact.Excluding(st), redact.ByName(context.Background())
	for dir, want := range map[string]bool{link + "/client-a": true, real + "/client-a": true, "/other/client-a": false, "file://server/client-a": false} {
		if got, err := rule.JudgeFolder(byName, dir); got != want || err != nil {
			t.Errorf("%s = %v, %v", dir, got, err)
		}
	}
	if got, err := rule.JudgeFolder(redact.NetworkByName(context.Background()), "file://server/client-a"); got || err != nil {
		t.Errorf("a folder on the network = %v, %v", got, err)
	}
	// Every write goes by the context too.
	must(t, st.UpsertSession(byName, session.Session{SessionID: "s1", AccountID: account, Cwd: "/other/client-a"}))
	must(t, st.UpsertTranscriptLines(byName, []session.TranscriptLine{{SessionID: "s1", AccountID: account, Line: map[string]any{"cwd": "/other/client-a"}}}))
	must(t, st.UpsertSubagentLine(byName, session.SubagentLine{SessionID: "s1", SubagentID: "a", AccountID: account, Line: map[string]any{"cwd": "/other/client-a"}}))
	must(t, st.InsertHookEvent(byName, session.Doc{"session_id": "s1", "account_id": account, "cwd": "/other/client-a"}))
}

// The folders that are not on the network are followed as without it.
func TestNetworkByNameFollowsTheLocalFolders(t *testing.T) {
	real, link := linked(t)
	st, _ := excluding(t, []string{real + "/client-*"}, redact.LocalFolders())
	rule := redact.Excluding(st)
	if got, err := rule.JudgeFolder(redact.NetworkByName(context.Background()), link+"/client-a"); !got || err != nil {
		t.Errorf("%v, %v", got, err)
	}
	if got, err := rule.JudgeFolder(redact.ByName(context.Background()), link+"/client-a"); got || err != nil {
		t.Errorf("by name: %v, %v", got, err)
	}
}
