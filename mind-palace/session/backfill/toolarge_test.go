package backfill_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

func TestSessionGoesOn(t *testing.T) {
	dir := t.TempDir()
	const small = `{"type":"human","text":"hello"}` + "\n"
	big := fmt.Sprintf(`{"type":"human","text":%q}`, strings.Repeat("x", 5000)) + "\n"
	writeSession(t, dir, "-Users-test-myproject", sessionID, small+big+small+`{"type":"custom-title","customTitle":"after it"}`+"\n")
	writeSession(t, dir, "-Users-test-myproject", "other", small+big+big)
	inner := memsession.New()

	stats := run(t, linestore.Wrap(sessiontest.WithLineLimit(inner, 4096)), dir, "acc", nil)
	if want := (backfill.Stats{Sessions: 2, Lines: 4, TooLarge: 3}); stats != want {
		t.Errorf("stats = %+v, want %+v", stats, want)
	}
	var seqs []any
	for _, d := range lines(t, inner, "acc", sessionID) {
		seqs = append(seqs, d["seq"])
	}
	if fmt.Sprint(seqs) != "[0 2 3]" {
		t.Errorf("stored lines %v, want 0, 2 and 3", seqs)
	}
	sess, err := inner.GetSession(context.Background(), "acc", sessionID)
	if err != nil || sess["title"] != "after it" {
		t.Errorf("the session's title = %v, %v; want the one after the large line", sess["title"], err)
	}
}

// batchSizes are the lines of each transcript write.
type batchSizes struct {
	session.Store
	sizes []int
}

func (s *batchSizes) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	s.sizes = append(s.sizes, len(lines))
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func TestRunCutsBatches(t *testing.T) {
	dir := t.TempDir()
	part := fmt.Sprintf(`{"text":%q}`, strings.Repeat("x", linebatch.MaxBytes*2/5)) + "\n"
	writeSession(t, dir, "-p", sessionID, strings.Repeat("{}\n", linebatch.MaxLines+1)+part+part+part)
	st := &batchSizes{Store: memsession.New()}
	if stats := run(t, st, dir, "acc", nil); stats.Lines != linebatch.MaxLines+4 {
		t.Errorf("stats = %+v", stats)
	}
	if fmt.Sprint(st.sizes) != "[500 3 1]" {
		t.Errorf("batches of %v lines, want 500, 3 and 1", st.sizes)
	}
}
