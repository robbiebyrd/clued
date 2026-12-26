package catchup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
	"github.com/robbiebyrd/clued/mind-palace/session/restore"
)

// overHTTP is the store of a client whose server keeps its sessions in backing.
func overHTTP(t *testing.T, backing session.Store) session.Store {
	t.Helper()
	srv := httptest.NewServer(sessionapi.Handler(backing, sessionapi.Options{Account: func(*http.Request) (string, bool) { return account, true }}))
	t.Cleanup(srv.Close)
	c, err := remote.New(session.Config{ServerURL: srv.URL, ServerToken: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return remotesession.New(c)
}

// The lines of the agents of two workflows are stored once, a run that comes
// later too, and a restore puts them where they were.
func TestRunStoresTheAgentsOfWorkflows(t *testing.T) {
	for name, client := range map[string]func(*testing.T, session.Store) session.Store{
		"in memory":     func(_ *testing.T, st session.Store) session.Store { return st },
		"over the wire": overHTTP,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.sid = "s1"
			f.transcript = filepath.Join(filepath.Dir(f.transcript), "s1.jsonl")
			f.sessionDir = filepath.Join(filepath.Dir(f.transcript), "s1")
			backing := memsession.New()
			st := client(t, backing)
			ctx := context.Background()
			if err := st.UpsertSession(ctx, session.Session{SessionID: f.sid, AccountID: account, TranscriptPath: f.transcript}); err != nil {
				t.Fatal(err)
			}
			run := func(run, file string) string {
				return filepath.Join(f.sessionDir, "subagents", "workflows", run, file)
			}
			write(t, f.transcript, lines(1, 0))
			write(t, filepath.Join(f.sessionDir, "subagents", "agent-a.jsonl"), lines(1, 0))
			write(t, run("wf_1", "agent-a.jsonl"), lines(600, 0))
			write(t, run("wf_1", "agent-a.meta.json"), `{"inWorkflowRun":true}`)
			write(t, run("wf_1", "journal.jsonl"), lines(9, 0))
			if rep := f.mustRun(st); rep != (Report{Lines: 1, Subagents: 601, Blobs: 1}) {
				t.Fatalf("first run: %+v", rep)
			}
			if rep := f.mustRun(st); rep != (Report{}) {
				t.Fatalf("a run without news: %+v", rep)
			}
			write(t, run("wf_2", "agent-a.jsonl"), lines(2, 0))
			appendTo(t, run("wf_1", "agent-a.jsonl"), lines(1, 600))
			if rep := f.mustRun(st); rep != (Report{Subagents: 3}) {
				t.Fatalf("a run of a workflow more: %+v", rep)
			}

			ids, err := st.SubagentIDs(ctx, account, f.sid)
			if err != nil || !reflect.DeepEqual(ids, []string{"agent-a", "wf_1.agent-a", "wf_2.agent-a"}) {
				t.Fatalf("subagents: %v %v", ids, err)
			}
			docs, err := st.SubagentLines(ctx, account, f.sid, "wf_1.agent-a")
			if err != nil || len(docs) != 601 || uuid(docs[600]) != uuid(session.Doc{"line": map[string]any{"uuid": "u600"}}) {
				t.Fatalf("wf_1.agent-a has %d lines, %v", len(docs), err)
			}

			to := t.TempDir()
			res, err := restore.Session(ctx, st, account, restore.Args{SessionID: f.sid, ProjectsDir: to}, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if res.FilesWritten != 5 {
				t.Errorf("restored: %+v", res)
			}
			// The restored files are the same agents to a run.
			f.transcript = filepath.Join(to, filepath.Base(filepath.Dir(f.transcript)), "s1.jsonl")
			f.projects, f.stateDir = to, t.TempDir()
			if rep := f.mustRun(st); rep != (Report{Lines: 1, Subagents: 604, Blobs: 1}) {
				t.Errorf("a run over the restored files: %+v", rep)
			}
			if again, err := st.SubagentIDs(ctx, account, f.sid); err != nil || !reflect.DeepEqual(again, ids) {
				t.Errorf("subagents after it: %v %v", again, err)
			}
		})
	}
}
