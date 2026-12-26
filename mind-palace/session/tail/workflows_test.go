package tail

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// runFile is the path of a file of a workflow's run.
func runFile(sessionDir, run, name string) string {
	return filepath.Join(sessionDir, "subagents", "workflows", run, name)
}

func writeRun(t *testing.T, sessionDir, run, name, content string) string {
	t.Helper()
	path := runFile(sessionDir, run, name)
	mkdir(t, filepath.Dir(path))
	write(t, path, content)
	return path
}

func ids(t *testing.T, st *memsession.Store, sessionID string) []string {
	t.Helper()
	got, err := st.SubagentIDs(context.Background(), account, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Two runs have an agent file of the same name, and so has the session itself.
func TestMirrorArtifactsStoresTheAgentsOfWorkflows(t *testing.T) {
	st := &recordingStore{Store: memsession.New()}
	sessionDir := filepath.Join(t.TempDir(), "s")
	mkdir(t, filepath.Join(sessionDir, "subagents"))
	write(t, filepath.Join(sessionDir, "subagents", "agent-a.jsonl"), jsonLines(1, 0))
	first := writeRun(t, sessionDir, "wf_1", "agent-a.jsonl", jsonLines(2, 10))
	writeRun(t, sessionDir, "wf_1", "agent-a.meta.json", `{"run":1}`)
	writeRun(t, sessionDir, "wf_1", "journal.jsonl", jsonLines(5, 0))
	writeRun(t, sessionDir, "wf_2", "agent-a.jsonl", jsonLines(3, 20))
	writeRun(t, sessionDir, "wf_2", "agent-a.meta.json", `{"run":2}`)
	ctx := context.Background()

	seen, counts, err := MirrorArtifacts(ctx, st, account, "s", sessionDir, "", host, nil)
	if err != nil || counts != (Counts{Subagents: 6, Blobs: 2, Dirs: 1}) {
		t.Fatalf("first pass: %+v %v", counts, err)
	}
	if got, want := ids(t, st.Store, "s"), []string{"agent-a", "wf_1.agent-a", "wf_2.agent-a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("subagents: %v, want %v", got, want)
	}
	for id, want := range map[string]string{"agent-a": "u0", "wf_1.agent-a": "u10", "wf_2.agent-a": "u20"} {
		if l := subLines(t, st.Store, "s", id)[0]; l["seq"] != 0 || l["line"].(map[string]any)["uuid"] != want {
			t.Errorf("%s begins with %v, want %s", id, l, want)
		}
	}
	for name, want := range map[string]string{"wf_1.agent-a.meta.json": `{"run":1}`, "wf_2.agent-a.meta.json": `{"run":2}`} {
		if d := blobNamed(t, st.Store, "s", "subagent-meta", name); d == nil || d["content"] != want {
			t.Errorf("%s: %v", name, d)
		}
	}

	again, counts, err := MirrorArtifacts(ctx, st, account, "s", sessionDir, "", host, seen)
	if err != nil || counts != (Counts{Dirs: 1}) || !reflect.DeepEqual(again, seen) {
		t.Fatalf("a pass without news: %+v %v %v", counts, err, again)
	}

	appendTo(t, first, jsonLines(1, 12))
	writeRun(t, sessionDir, "wf_3", "agent-c.jsonl", jsonLines(1, 0))
	_, counts, err = MirrorArtifacts(ctx, st, account, "s", sessionDir, "", host, seen)
	if err != nil || counts.Subagents != 2 {
		t.Fatalf("a line more and a run more: %+v %v", counts, err)
	}
	if n := len(subLines(t, st.Store, "s", "wf_1.agent-a")); n != 3 {
		t.Errorf("wf_1 has %d lines, want 3", n)
	}
	if n := len(subLines(t, st.Store, "s", "wf_3.agent-c")); n != 1 {
		t.Errorf("wf_3 has %d lines, want 1", n)
	}
}

// What the ids have no place for is left out, never stored under another name,
// and a file beside the normal ones does not pass for one of a run.
func TestMirrorArtifactsLeavesOutWhatIsNoWorkflowAgent(t *testing.T) {
	st := memsession.New()
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	writeRun(t, sessionDir, "wf_1", "agent-a.jsonl", jsonLines(1, 0))
	for _, f := range [][2]string{
		{"wf_1", "agent-a.b.jsonl"}, {"wf_1", "other.jsonl"}, {"wf_1", "agent-a.txt"}, {"wf_1", "other.meta.json"},
		{"run", "agent-a.jsonl"}, {"wf_1.agent-a", "agent-b.jsonl"}, {".", "agent-top.jsonl"}, {"wf_1/deeper", "agent-d.jsonl"},
	} {
		writeRun(t, sessionDir, f[0], f[1], jsonLines(1, 0))
	}
	write(t, filepath.Join(sessionDir, "subagents", "wf_1.agent-a.jsonl"), jsonLines(4, 50))
	write(t, filepath.Join(sessionDir, "subagents", "wf_1.agent-a.meta.json"), "{}")

	if _, _, err := MirrorArtifacts(context.Background(), st, account, "s", sessionDir, "", host, nil); err != nil {
		t.Fatal(err)
	}
	if got := ids(t, st, "s"); !reflect.DeepEqual(got, []string{"wf_1.agent-a"}) {
		t.Errorf("subagents: %v", got)
	}
	if got := subLines(t, st, "s", "wf_1.agent-a"); len(got) != 1 || got[0]["line"].(map[string]any)["uuid"] != "u0" {
		t.Errorf("the agent of the run: %v", got)
	}
	if got := blobs(t, st, "s"); len(got) != 0 {
		t.Errorf("blobs: %v", got)
	}
}

func TestMirrorArtifactsFollowsNoLinkToARun(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	writeRun(t, outside, "wf_1", "agent-a.jsonl", jsonLines(1, 0))
	real := filepath.Join(outside, "subagents", "workflows")
	for name, link := range map[string][2]string{
		"the folder of the runs": {real, "subagents/workflows"},
		"a run":                  {filepath.Join(real, "wf_1"), "subagents/workflows/wf_1"},
		"a file":                 {filepath.Join(real, "wf_1", "agent-a.jsonl"), "subagents/workflows/wf_1/agent-a.jsonl"},
	} {
		t.Run(name, func(t *testing.T) {
			sessionDir := t.TempDir()
			at := filepath.Join(sessionDir, filepath.FromSlash(link[1]))
			mkdir(t, filepath.Dir(at))
			if err := os.Symlink(link[0], at); err != nil {
				t.Skip(err)
			}
			_, counts, err := MirrorArtifacts(context.Background(), memsession.New(), account, "s", sessionDir, "", host, nil)
			if err != nil || counts != (Counts{Dirs: 1}) {
				t.Errorf("%+v %v", counts, err)
			}
		})
	}
}

// A run that is gone or cannot be listed costs the others nothing, and one that
// cannot be listed is not sent again when it can.
func TestMirrorArtifactsWhenARunCannotBeRead(t *testing.T) {
	sessionDir := filepath.Join(t.TempDir(), "s")
	for _, run := range []string{"wf_1", "wf_2", "wf_3"} {
		writeRun(t, sessionDir, run, "agent-a.jsonl", jsonLines(1, 0))
	}
	runs := filepath.Join(sessionDir, "subagents", "workflows")
	st := &recordingStore{Store: memsession.New()}
	pass := func(seen map[string]FileStamp) map[string]FileStamp {
		t.Helper()
		seen, _, err := MirrorArtifacts(context.Background(), st, account, "s", sessionDir, "", host, seen)
		if err != nil {
			t.Fatal(err)
		}
		return seen
	}
	all := pass(nil)
	if len(all) != 3 {
		t.Fatalf("stamps: %v", all)
	}
	if err := os.RemoveAll(filepath.Join(runs, "wf_1")); err != nil {
		t.Fatal(err)
	}
	left := pass(all)
	if len(left) != 2 {
		t.Errorf("without wf_1: %v", left)
	}
	for _, dir := range []string{filepath.Join(runs, "wf_2"), runs} {
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o755) })
		if _, err := os.ReadDir(dir); err == nil {
			t.Skip("this user reads every folder")
		}
		if got := pass(left); !reflect.DeepEqual(got, left) {
			t.Errorf("%s cannot be listed: %v, want %v", filepath.Base(dir), got, left)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if got := pass(left); !reflect.DeepEqual(got, left) {
			t.Errorf("%s can be listed again: %v", filepath.Base(dir), got)
		}
	}
	if got := st.seqs(); !reflect.DeepEqual(got, []int{0, 0, 0}) {
		t.Errorf("lines were sent again: %v", got)
	}
}

// The files of runs are among the others by their size, go in batches, and keep
// what was stored before a failure.
func TestMirrorArtifactsTreatsWorkflowAgentsAsTheOthers(t *testing.T) {
	st := &recordingStore{Store: memsession.New(), fail: 3}
	sessionDir := filepath.Join(t.TempDir(), "s")
	mkdir(t, filepath.Join(sessionDir, "subagents"))
	write(t, filepath.Join(sessionDir, "subagents", "agent-m.jsonl"), jsonLines(20, 0))
	writeRun(t, sessionDir, "wf_1", "agent-l.jsonl", jsonLines(700, 0))
	writeRun(t, sessionDir, "wf_2", "agent-s.jsonl", jsonLines(3, 0))
	key := "subagents/workflows/wf_1/agent-l.jsonl"

	// The third call of the store is the first batch of the longest file.
	seen, _, err := MirrorArtifacts(context.Background(), st, account, "s", sessionDir, "", host, nil)
	if fes := FileErrors(err); len(fes) != 1 || fes[0].Key != key || !reflect.DeepEqual(st.sizes(), []int{3, 20}) {
		t.Fatalf("first pass: %v, batches %v", err, st.sizes())
	}
	st.fail = 5
	seen, _, err = MirrorArtifacts(context.Background(), st, account, "s", sessionDir, "", host, seen)
	if err == nil || seen[key].Seq != 500 {
		t.Fatalf("second pass: %v, %+v", err, seen[key])
	}
	if _, _, err = MirrorArtifacts(context.Background(), st, account, "s", sessionDir, "", host, seen); err != nil {
		t.Fatal(err)
	}
	if got := st.sizes(); !reflect.DeepEqual(got, []int{3, 20, 500, 200}) {
		t.Errorf("batches: %v", got)
	}

	big := writeRun(t, sessionDir, "wf_2", "agent-s.meta.json", "")
	if err := os.Truncate(big, session.MaxDocument); err != nil {
		t.Fatal(err)
	}
	if _, _, err = MirrorArtifacts(context.Background(), st, account, "s", sessionDir, "", host, seen); !errors.Is(err, session.ErrTooLarge) {
		t.Errorf("a meta file that is too large: %v", err)
	}
}

func TestMirrorArtifactsKeepsTheStampsOfRunsWhenItsTimeIsOver(t *testing.T) {
	sessionDir := filepath.Join(t.TempDir(), "s")
	writeRun(t, sessionDir, "wf_1", "agent-a.jsonl", jsonLines(1, 0))
	seen, _, err := MirrorArtifacts(context.Background(), memsession.New(), account, "s", sessionDir, "", host, nil)
	if err != nil || len(seen) != 1 {
		t.Fatal(seen, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, _, _ := MirrorArtifacts(ctx, memsession.New(), account, "s", sessionDir, "", host, seen); !reflect.DeepEqual(got, seen) {
		t.Errorf("stamps: %v, want %v", got, seen)
	}
}

func TestWatchArtifactsFindsARunThatAppearsLater(t *testing.T) {
	st := &recordingStore{Store: memsession.New()}
	sessionDir := filepath.Join(t.TempDir(), "s")
	mkdir(t, sessionDir)
	stop := WatchArtifacts("s", sessionDir, "", account, host, st, fast)
	defer stop()
	for i, run := range []string{"wf_1", "wf_2"} {
		path := writeRun(t, sessionDir, run, "agent-a.jsonl", jsonLines(1, 0))
		eventually(t, run, func() bool { return len(st.seqs()) == 2*i+1 })
		appendTo(t, path, jsonLines(1, 1))
		eventually(t, run+" goes on", func() bool { return len(st.seqs()) == 2*i+2 })
	}
	if got := st.seqs(); !slices.Equal(got, []int{0, 1, 0, 1}) {
		t.Errorf("seqs: %v", got)
	}
	if got := strings.Join(ids(t, st.Store, "s"), " "); got != "wf_1.agent-a wf_2.agent-a" {
		t.Errorf("subagents: %s", got)
	}
}

// BenchmarkMirrorArtifactsOfManyRuns is a poll of the daemon without news.
func BenchmarkMirrorArtifactsOfManyRuns(b *testing.B) {
	sessionDir := b.TempDir()
	for r := range 100 {
		dir := filepath.Dir(runFile(sessionDir, fmt.Sprintf("wf_%d", r), "x"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for a := range 10 {
			for _, ext := range []string{".jsonl", ".meta.json"} {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("agent-%d%s", a, ext)), []byte("{}\n"), 0o644); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	st := memsession.New()
	seen, _, err := MirrorArtifacts(context.Background(), st, account, "s", sessionDir, "", host, nil)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		seen, _, _ = MirrorArtifacts(context.Background(), st, account, "s", sessionDir, "", host, seen)
	}
}
