package tail

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// SubagentTranscripts lists the files of which MirrorArtifacts stores lines, and
// no others.
func TestSubagentTranscriptsAreThoseThatAreMirrored(t *testing.T) {
	st := memsession.New()
	dir := filepath.Join(t.TempDir(), "s")
	if got, err := SubagentTranscripts(dir); len(got) != 0 || err != nil {
		t.Fatalf("without a folder: %q, %v", got, err)
	}
	mkdir(t, filepath.Join(dir, "subagents", "folder.jsonl"))
	want := []string{filepath.Join(dir, "subagents", "agent-a.jsonl")}
	write(t, want[0], jsonLines(1, 0))
	for _, name := range []string{"agent-a.meta.json", "wf_1.agent-b.jsonl", "notes.txt"} {
		write(t, filepath.Join(dir, "subagents", name), jsonLines(1, 0))
	}
	if err := os.Symlink(want[0], filepath.Join(dir, "subagents", "agent-l.jsonl")); err != nil {
		t.Skip(err)
	}
	want = append(want, writeRun(t, dir, "wf_1", "agent-a.jsonl", jsonLines(1, 0)))
	writeRun(t, dir, "wf_1", "journal.jsonl", jsonLines(1, 0))
	writeRun(t, dir, "other", "agent-a.jsonl", jsonLines(1, 0))
	got, err := SubagentTranscripts(dir)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("files = %q, %v, want %q", got, err, want)
	}
	if _, _, err := MirrorArtifacts(context.Background(), st, account, "s", dir, "", host, nil); err != nil {
		t.Fatal(err)
	}
	if stored := ids(t, st, "s"); len(stored) != len(want) {
		t.Errorf("lines of %q are stored, want of %d files", stored, len(want))
	}
}
