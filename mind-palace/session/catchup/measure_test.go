package catchup

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// TestMeasureAFileOfALongSession says what a hook takes for a new file of a session whose
// transcript has as many MiB as CLUED_TEST_TRANSCRIPT_MIB names, and is stored:
//
//	CLUED_TEST_TRANSCRIPT_MIB=1536 go test ./session/catchup -run TestMeasureAFile -v
func TestMeasureAFileOfALongSession(t *testing.T) {
	mib, _ := strconv.Atoi(os.Getenv("CLUED_TEST_TRANSCRIPT_MIB"))
	if mib == 0 {
		t.Skip("CLUED_TEST_TRANSCRIPT_MIB is not set")
	}
	f := newFixture(t)
	write(t, f.transcript, "")
	out, err := os.Create(f.transcript)
	if err != nil {
		t.Fatal(err)
	}
	w, size, n := bufio.NewWriterSize(out, 1<<20), 0, 0
	for ; size < mib<<20; n++ { // a call with a result of 1 to 40 KiB
		id := fmt.Sprintf("toolu_%020d", n)
		wrote, _ := w.WriteString(says("/own", calls(id)) + says("/own", has(id)+`,"toolUseResult":"`+strings.Repeat(`a \"word\" `, 100+n*37%4000)+`"`))
		size += wrote
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveState(filepath.Join(f.stateDir, f.sid+".json"), state{Offset: int64(size), Seq: 2 * n}); err != nil {
		t.Fatal(err)
	}
	store := newStore()
	p := f.paths()
	p.StoreFor = func(context.Context, string) (session.Store, error) { return store, nil }
	for run := range 8 {
		name := fmt.Sprintf("toolu_%020d.txt", n-1-run)
		write(t, filepath.Join(f.sessionDir, "tool-results", name), "x")
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second) // a hook's capture
		began := time.Now()
		rep, err := Run(ctx, store, p, f.stateDir)
		took := time.Since(began)
		cancel()
		info, _ := os.Stat(filepath.Join(f.stateDir, f.sid+".json"))
		t.Logf("%d MiB, %d calls, run %d with one new file: %v, %d files stored, a state of %d KiB, %v", mib, n, run+1, took.Round(time.Millisecond), rep.Blobs, info.Size()>>10, err)
	}
}
