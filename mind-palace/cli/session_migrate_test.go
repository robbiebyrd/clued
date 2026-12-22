package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

func TestMigrateAgentEventsRefusesRemote(t *testing.T) {
	sessionEnv(t, memsession.New())
	t.Setenv("CLUED_SERVER_URL", "https://clued.example.com")
	r := runSession(t, "migrate", "agent-events")
	if r.code == 0 || !strings.Contains(r.stdout+r.stderr, "the server fills its own store") {
		t.Errorf("code %d, out %q, err %q", r.code, r.stdout, r.stderr)
	}
}

func TestMigrateAgentEventsReportsCount(t *testing.T) {
	st := memsession.New()
	sessionEnv(t, st)
	ctx := context.Background()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "m1", AccountID: testAccount, LastSeen: sessionT0}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Stop", "UserPromptSubmit", "Stop"} {
		if err := st.InsertHookEvent(ctx, session.Doc{"session_id": "m1", "account_id": testAccount, "hook_event_name": name}); err != nil {
			t.Fatal(err)
		}
	}
	r := runSessionConfig(t, filepath.Join(t.TempDir(), "none.json"), "migrate", "agent-events", "--requeue-skipped")
	if r.code != 0 || !strings.Contains(r.stdout, `"filled": 3`) || !strings.Contains(r.stdout, `"requeued"`) {
		t.Fatalf("code %d, out %q, err %q", r.code, r.stdout, r.stderr)
	}
	if left, _ := st.HookEventsWithout(ctx, "agent_event", nil, 10); len(left) != 0 {
		t.Errorf("%d events left without agent_event", len(left))
	}
	r = runSession(t, "migrate", "agent-events")
	if !strings.Contains(r.stdout, `"filled": 0`) {
		t.Errorf("second run: %q", r.stdout)
	}
}
