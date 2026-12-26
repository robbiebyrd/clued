package tail

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/linebatch"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const account = "acc-watcher"

var host = &session.HostInfo{Hostname: "test"}

func blobs(t *testing.T, st *memsession.Store, sessionID string) []session.Doc {
	t.Helper()
	docs, err := st.Blobs(context.Background(), account, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func blobNamed(t *testing.T, st *memsession.Store, sessionID, blobType, name string) session.Doc {
	t.Helper()
	for _, d := range blobs(t, st, sessionID) {
		if d["blob_type"] == blobType && d["name"] == name {
			return d
		}
	}
	return nil
}

func subLines(t *testing.T, st *memsession.Store, sessionID, agent string) []session.Doc {
	t.Helper()
	docs, err := st.SubagentLines(context.Background(), account, sessionID, agent)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func mkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestWatchArtifactsCapturesToolResultBlob(t *testing.T) {
	st := memsession.New()
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	mkdir(t, sessionDir)
	stop := WatchArtifacts("sess-tr", sessionDir, filepath.Join(root, "fh"), account, host, st, fast)
	defer stop()

	dir := filepath.Join(sessionDir, "tool-results")
	mkdir(t, dir)
	write(t, filepath.Join(dir, "blob1.txt"), "tool output here")

	// The watcher may catch the file between its creation and its write and
	// mirror it empty first; the next poll sees the size change and mirrors
	// the content, so wait for that rather than for the name alone.
	var d session.Doc
	eventually(t, "tool-result blob with its content", func() bool {
		d = blobNamed(t, st, "sess-tr", "tool-result", "blob1.txt")
		return d != nil && d["content"] == "tool output here"
	})
	if d["encoding"] != "utf8" {
		t.Fatalf("unexpected blob: %v", d)
	}
}

func TestWatchArtifactsCapturesFileHistoryAsBase64(t *testing.T) {
	st := memsession.New()
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	fh := filepath.Join(root, "fh", "sess-fh")
	mkdir(t, sessionDir)
	stop := WatchArtifacts("sess-fh", sessionDir, fh, account, host, st, fast)
	defer stop()

	mkdir(t, fh)
	write(t, filepath.Join(fh, "abc123@v1"), "binary file content")

	want := base64.StdEncoding.EncodeToString([]byte("binary file content"))
	var d session.Doc
	eventually(t, "file-history blob with its content", func() bool {
		d = blobNamed(t, st, "sess-fh", "file-history", "abc123@v1")
		return d != nil && d["content"] == want
	})
	if d["encoding"] != "base64" {
		t.Fatalf("unexpected blob: %v", d)
	}
}

func TestWatchArtifactsTailsSubagentJSONLAndMeta(t *testing.T) {
	st := memsession.New()
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	subDir := filepath.Join(sessionDir, "subagents")
	mkdir(t, subDir)
	agent := "agent-aabbccdd"
	write(t, filepath.Join(subDir, agent+".jsonl"), "{\"type\":\"user\",\"uuid\":\"u1\"}\nnot json\n{\"type\":\"assistant\",\"uuid\":\"u2\"}\n")
	write(t, filepath.Join(subDir, agent+".meta.json"), `{"agentId":"`+agent+`"}`)
	stop := WatchArtifacts("sess-sub", sessionDir, filepath.Join(root, "fh"), account, host, st, fast)
	defer stop()

	eventually(t, "3 subagent lines", func() bool { return len(subLines(t, st, "sess-sub", agent)) == 3 })
	lines := subLines(t, st, "sess-sub", agent)
	if lines[1]["line"].(map[string]any)["raw"] != "not json" {
		t.Fatalf("invalid JSON not wrapped: %v", lines[1])
	}
	if lines[0]["line"].(map[string]any)["uuid"] != "u1" {
		t.Fatalf("line not decoded: %v", lines[0])
	}
	if h, ok := lines[0]["host"].(session.Doc); !ok || h["hostname"] != "test" {
		t.Fatalf("host not passed through: %v", lines[0]["host"])
	}
	eventually(t, "meta blob", func() bool { return blobNamed(t, st, "sess-sub", "subagent-meta", agent+".meta.json") != nil })
	if d := blobNamed(t, st, "sess-sub", "subagent-meta", agent+".meta.json"); d["encoding"] != "utf8" {
		t.Fatalf("unexpected meta blob: %v", d)
	}
}

func TestWatchArtifactsUpdatesBlobWhenFileOverwritten(t *testing.T) {
	st := memsession.New()
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	dir := filepath.Join(sessionDir, "tool-results")
	mkdir(t, dir)
	f := filepath.Join(dir, "mutable.txt")
	write(t, f, "version 1")
	stop := WatchArtifacts("sess-mut", sessionDir, filepath.Join(root, "fh"), account, host, st, fast)
	defer stop()

	content := func() any {
		if d := blobNamed(t, st, "sess-mut", "tool-result", "mutable.txt"); d != nil {
			return d["content"]
		}
		return nil
	}
	eventually(t, "version 1", func() bool { return content() == "version 1" })
	write(t, f, "version 2")
	bumpMtime(t, f)
	eventually(t, "version 2", func() bool { return content() == "version 2" })
	if n := len(blobs(t, st, "sess-mut")); n != 1 {
		t.Fatalf("blob duplicated on overwrite: %d", n)
	}
}

// bumpMtime moves the file's mtime forward so a coarse filesystem clock
// cannot hide the overwrite from the mtime comparison.
func bumpMtime(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	later := info.ModTime().Add(2e9)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

// recordingStore wraps a real store and records every subagent line write, so
// a second tailer re-reading the file shows up even though upserts converge.
type recordingStore struct {
	*memsession.Store
	mu      sync.Mutex
	writes  []int
	batches []int // lines per store call
	fail    int   // the store call (counted from 1) that fails; 0 never
	calls   int
}

func (r *recordingStore) UpsertSubagentLine(ctx context.Context, l session.SubagentLine) error {
	return r.UpsertSubagentLines(ctx, []session.SubagentLine{l})
}

func (r *recordingStore) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	r.mu.Lock()
	r.calls++
	if r.calls == r.fail {
		r.mu.Unlock()
		return errors.New("store down")
	}
	for _, l := range lines {
		r.writes = append(r.writes, l.Seq)
	}
	r.batches = append(r.batches, len(lines))
	r.mu.Unlock()
	return r.Store.UpsertSubagentLines(ctx, lines)
}

func (r *recordingStore) sizes() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.batches...)
}

func (r *recordingStore) seqs() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.writes...)
}

func TestWatchArtifactsDoesNotStartDuplicateTailerWhenMtimeChanges(t *testing.T) {
	st := &recordingStore{Store: memsession.New()}
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	subDir := filepath.Join(sessionDir, "subagents")
	mkdir(t, subDir)
	agent := "agent-noduptest"
	f := filepath.Join(subDir, agent+".jsonl")
	write(t, f, "{\"type\":\"user\"}\n")
	stop := WatchArtifacts("sess-nodup", sessionDir, filepath.Join(root, "fh"), account, host, st, fast)
	defer stop()

	eventually(t, "first line", func() bool { return len(st.seqs()) == 1 })
	appendTo(t, f, "{\"type\":\"assistant\"}\n")
	bumpMtime(t, f)
	eventually(t, "second line", func() bool { return len(st.seqs()) >= 2 })
	time.Sleep(10 * fast.Interval) // a duplicate tailer would have re-written by now

	if got := st.seqs(); !reflect.DeepEqual(got, []int{0, 1}) {
		t.Fatalf("each line must be written exactly once with seq 0,1; got %v", got)
	}
	lines := subLines(t, st.Store, "sess-nodup", agent)
	if len(lines) != 2 || lines[1]["line"].(map[string]any)["type"] != "assistant" {
		t.Fatalf("unexpected lines: %v", lines)
	}
}

func TestWatchDirRetriesWhenOnChangeFails(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.txt"), "x")
	var mu sync.Mutex
	calls := 0
	stop := WatchDir(dir, func(name, fullPath string) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls < 3 {
			return errors.New("transient")
		}
		return nil
	}, Options{Interval: fast.Interval, WaitInterval: fast.WaitInterval, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	defer stop()
	eventually(t, "third attempt", func() bool { mu.Lock(); defer mu.Unlock(); return calls >= 3 })
	time.Sleep(10 * fast.Interval)
	mu.Lock()
	defer mu.Unlock()
	if calls != 3 {
		t.Fatalf("expected no calls after success, got %d", calls)
	}
}

func TestWatchArtifactsRetriesUnreadableBlobWithoutMtimeChange(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not restrict root")
	}
	st := memsession.New()
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	dir := filepath.Join(sessionDir, "tool-results")
	mkdir(t, dir)
	f := filepath.Join(dir, "locked.txt")
	write(t, f, "late content")
	if err := os.Chmod(f, 0); err != nil {
		t.Fatal(err)
	}
	logs := &lockedBuffer{}
	opts := fast
	opts.Logger = slog.New(slog.NewTextHandler(logs, nil))
	stop := WatchArtifacts("sess-lock", sessionDir, filepath.Join(root, "fh"), account, host, st, opts)
	defer stop()

	eventually(t, "read failure logged", func() bool { return strings.Contains(logs.String(), "will retry") })
	if blobNamed(t, st, "sess-lock", "tool-result", "locked.txt") != nil {
		t.Fatal("blob stored from an unreadable file")
	}
	if err := os.Chmod(f, 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, "blob after file became readable", func() bool {
		d := blobNamed(t, st, "sess-lock", "tool-result", "locked.txt")
		return d != nil && d["content"] == "late content"
	})
}

// lockedBuffer serialises access so the test can read the log while the
// watcher goroutine writes it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestMirrorArtifactsIsOneShotAndSkipsUnchangedFiles(t *testing.T) {
	st := &recordingStore{Store: memsession.New()}
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	fh := filepath.Join(root, "fh")
	mkdir(t, filepath.Join(sessionDir, "subagents"))
	mkdir(t, filepath.Join(sessionDir, "tool-results"))
	mkdir(t, fh)
	agent := filepath.Join(sessionDir, "subagents", "agent-1.jsonl")
	write(t, agent, "{\"a\":1}\n{\"b\":")
	write(t, filepath.Join(sessionDir, "subagents", "agent-1.meta.json"), "{}")
	write(t, filepath.Join(sessionDir, "subagents", "ignored.txt"), "x")
	write(t, filepath.Join(sessionDir, "tool-results", "r.txt"), "r")
	write(t, filepath.Join(fh, "h@v1"), "h")
	ctx := context.Background()

	seen, counts, err := MirrorArtifacts(ctx, st, account, "sess-once", sessionDir, fh, host, nil)
	if err != nil {
		t.Fatal(err)
	}
	if counts != (Counts{Subagents: 1, Blobs: 3, Dirs: 3}) {
		t.Fatalf("counts: %+v", counts)
	}
	want := []string{"file-history/h@v1", "subagents/agent-1.jsonl", "subagents/agent-1.meta.json", "tool-results/r.txt"}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("stamped keys: %v", keys)
	}
	if s := seen["subagents/agent-1.jsonl"]; s.Offset != int64(len("{\"a\":1}\n")) || s.Seq != 1 {
		t.Fatalf("partial line consumed: %+v", s)
	}

	again, counts, err := MirrorArtifacts(ctx, st, account, "sess-once", sessionDir, fh, host, seen)
	if err != nil || counts != (Counts{Dirs: 3}) || !reflect.DeepEqual(again, seen) {
		t.Fatalf("second pass changed something: %+v %v %v", counts, err, again)
	}

	appendTo(t, agent, "2}\n")
	bumpMtime(t, agent)
	seen, counts, err = MirrorArtifacts(ctx, st, account, "sess-once", sessionDir, fh, host, seen)
	if err != nil || counts.Subagents != 1 || counts.Blobs != 0 {
		t.Fatalf("third pass: %+v %v", counts, err)
	}
	if got := st.seqs(); !reflect.DeepEqual(got, []int{0, 1}) {
		t.Fatalf("subagent seqs: %v", got)
	}
	if s := seen["subagents/agent-1.jsonl"]; s.Seq != 2 {
		t.Fatalf("seq not advanced: %+v", s)
	}
}

func TestMirrorArtifactsResetsShrunkSubagentTranscript(t *testing.T) {
	st := &recordingStore{Store: memsession.New()}
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	agent := filepath.Join(sessionDir, "subagents", "agent-2.jsonl")
	mkdir(t, filepath.Dir(agent))
	write(t, agent, "{\"a\":1}\n{\"b\":2}\n{\"c\":3}\n")
	ctx := context.Background()
	seen, _, err := MirrorArtifacts(ctx, st, account, "sess-shrink", sessionDir, "", host, nil)
	if err != nil {
		t.Fatal(err)
	}
	write(t, agent, "{\"z\":9}\n")
	bumpMtime(t, agent)
	seen, counts, err := MirrorArtifacts(ctx, st, account, "sess-shrink", sessionDir, "", host, seen)
	if err != nil || counts.Subagents != 1 {
		t.Fatalf("after shrink: %+v %v", counts, err)
	}
	if s := seen["subagents/agent-2.jsonl"]; s.Seq != 1 || s.Offset != int64(len("{\"z\":9}\n")) {
		t.Fatalf("stamp after shrink: %+v", s)
	}
	if got := st.seqs(); !reflect.DeepEqual(got, []int{0, 1, 2, 0}) {
		t.Fatalf("seqs: %v", got)
	}
}

// refusingStore rejects every blob with the given error.
type refusingStore struct {
	*memsession.Store
	err error
}

func (r *refusingStore) UpsertBlob(context.Context, session.Blob) error { return r.err }

func TestMirrorArtifactsReportsFailuresPerFileAndLeavesThemUnstamped(t *testing.T) {
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	mkdir(t, filepath.Join(sessionDir, "tool-results"))
	write(t, filepath.Join(sessionDir, "tool-results", "big.txt"), "big")
	st := &refusingStore{Store: memsession.New(), err: session.ErrTooLarge}
	seen, counts, err := MirrorArtifacts(context.Background(), st, account, "sess-fail", sessionDir, "", host, nil)
	if counts.Blobs != 0 || len(seen) != 0 {
		t.Fatalf("failed file stamped: %+v %v", counts, seen)
	}
	fes := FileErrors(err)
	if len(fes) != 1 || fes[0].Key != "tool-results/big.txt" || fes[0].Op != OpStore || !errors.Is(fes[0], session.ErrTooLarge) || fes[0].Stamp.Size != 3 {
		t.Fatalf("file errors: %v", err)
	}
	if !errors.Is(err, session.ErrTooLarge) {
		t.Fatalf("joined error does not unwrap: %v", err)
	}

	if os.Geteuid() != 0 {
		unreadable := filepath.Join(sessionDir, "tool-results", "locked.txt")
		write(t, unreadable, "x")
		if err := os.Chmod(unreadable, 0); err != nil {
			t.Fatal(err)
		}
		_, _, err = MirrorArtifacts(context.Background(), memsession.New(), account, "sess-fail", sessionDir, "", host, nil)
		var found bool
		for _, fe := range FileErrors(err) {
			found = found || (fe.Key == "tool-results/locked.txt" && fe.Op == OpRead)
		}
		if !found {
			t.Fatalf("read failure not reported: %v", err)
		}
	}
}

func TestMirrorArtifactsStopsOnCancelledContext(t *testing.T) {
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	mkdir(t, filepath.Join(sessionDir, "tool-results"))
	write(t, filepath.Join(sessionDir, "tool-results", "r.txt"), "r")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	prev := map[string]FileStamp{"tool-results/old.txt": {Size: 1}}
	seen, counts, err := MirrorArtifacts(ctx, memsession.New(), account, "sess-ctx", sessionDir, "", host, prev)
	if !errors.Is(err, context.Canceled) || counts.Blobs != 0 {
		t.Fatalf("expected context error, got %v (%+v)", err, counts)
	}
	if !reflect.DeepEqual(seen, prev) {
		t.Fatalf("previous stamps not kept: %v", seen)
	}
}

func TestReadLinesReportsOffsets(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a.jsonl")
	write(t, f, "{\"a\":1}\r\n\n  \n{\"b\":2}\n{\"c\":")
	lines, end, err := ReadLines(f, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || lines[0].Text != `{"a":1}` || lines[1].Text != `{"b":2}` {
		t.Fatalf("lines: %+v", lines)
	}
	if lines[0].End != 9 || lines[1].End != 21 || end != 21 {
		t.Fatalf("offsets: %+v end %d", lines, end)
	}
	lines, end, err = ReadLines(f, 21)
	if err != nil || len(lines) != 0 || end != 21 {
		t.Fatalf("partial tail: %+v %d %v", lines, end, err)
	}
	if _, _, err := ReadLines(filepath.Join(t.TempDir(), "missing"), 0); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if got := DecodeLine("nope"); got.(map[string]any)["raw"] != "nope" {
		t.Fatalf("DecodeLine: %v", got)
	}
}

// jsonLines is n subagent transcript lines numbered from from.
func jsonLines(n, from int) string {
	var b strings.Builder
	for i := from; i < from+n; i++ {
		fmt.Fprintf(&b, "{\"uuid\":\"u%d\"}\n", i)
	}
	return b.String()
}

func seqRange(from, to int) []int {
	out := make([]int, 0, to-from)
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

func TestMirrorArtifactsSendsSubagentLinesInBatches(t *testing.T) {
	st := &recordingStore{Store: memsession.New()}
	sessionDir := filepath.Join(t.TempDir(), "s")
	agent := filepath.Join(sessionDir, "subagents", "agent-b.jsonl")
	mkdir(t, filepath.Dir(agent))
	write(t, agent, jsonLines(1200, 0))
	seen, counts, err := MirrorArtifacts(context.Background(), st, account, "sess-batch", sessionDir, "", host, nil)
	if err != nil || counts.Subagents != 1200 {
		t.Fatalf("pass: %+v %v", counts, err)
	}
	if got := st.sizes(); !reflect.DeepEqual(got, []int{500, 500, 200}) {
		t.Fatalf("store calls: %v, want one per batch of at most 500", got)
	}
	if got := st.seqs(); !reflect.DeepEqual(got, seqRange(0, 1200)) {
		t.Fatalf("seqs not 0..1199 in order")
	}
	if s := seen["subagents/agent-b.jsonl"]; s.Seq != 1200 || s.Offset != int64(len(jsonLines(1200, 0))) {
		t.Fatalf("stamp: %+v", s)
	}
}

func TestMirrorArtifactsKeepsSubagentBatchesStoredBeforeAFailure(t *testing.T) {
	st := &recordingStore{Store: memsession.New(), fail: 2}
	sessionDir := filepath.Join(t.TempDir(), "s")
	agent := filepath.Join(sessionDir, "subagents", "agent-f.jsonl")
	key := "subagents/agent-f.jsonl"
	mkdir(t, filepath.Dir(agent))
	write(t, agent, jsonLines(1200, 0))
	ctx := context.Background()
	seen, counts, err := MirrorArtifacts(ctx, st, account, "sess-partial", sessionDir, "", host, nil)
	fes := FileErrors(err)
	if len(fes) != 1 || fes[0].Key != key || fes[0].Op != OpStore || counts.Subagents != 500 {
		t.Fatalf("pass with a failing second batch: %+v %v", counts, err)
	}
	first := int64(len(jsonLines(500, 0)))
	if s := seen[key]; s.Seq != 500 || s.Offset != first {
		t.Fatalf("stamp after the failure: %+v, want seq 500 at offset %d", s, first)
	}
	info, err := os.Stat(agent)
	if err != nil {
		t.Fatal(err)
	}
	// The error's stamp is the file as found with what was stored, for a
	// caller that records it instead of retrying.
	if s := fes[0].Stamp; s.Seq != 500 || s.Offset != first || s.Size != info.Size() || s.MTime != info.ModTime().UnixNano() {
		t.Fatalf("error stamp: %+v", s)
	}

	// The file did not change, yet the next pass sends the rest, and only the rest.
	seen, counts, err = MirrorArtifacts(ctx, st, account, "sess-partial", sessionDir, "", host, seen)
	if err != nil || counts.Subagents != 700 {
		t.Fatalf("retry: %+v %v", counts, err)
	}
	if got := st.sizes(); !reflect.DeepEqual(got, []int{500, 500, 200}) {
		t.Fatalf("stored batches: %v", got)
	}
	if got := st.seqs(); !reflect.DeepEqual(got, seqRange(0, 1200)) {
		t.Fatalf("a line was sent twice or skipped")
	}
	if s := seen[key]; s.Seq != 1200 || s.Size != info.Size() {
		t.Fatalf("final stamp: %+v", s)
	}
	if n := len(subLines(t, st.Store, "sess-partial", "agent-f")); n != 1200 {
		t.Fatalf("stored %d lines", n)
	}
}

func TestMirrorArtifactsKeepsTheOffsetWhenTheFirstBatchFails(t *testing.T) {
	st := &recordingStore{Store: memsession.New()}
	sessionDir := filepath.Join(t.TempDir(), "s")
	agent := filepath.Join(sessionDir, "subagents", "agent-k.jsonl")
	key := "subagents/agent-k.jsonl"
	mkdir(t, filepath.Dir(agent))
	write(t, agent, jsonLines(3, 0))
	ctx := context.Background()
	seen, _, err := MirrorArtifacts(ctx, st, account, "sess-keep", sessionDir, "", host, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendTo(t, agent, jsonLines(2, 3))
	bumpMtime(t, agent)
	st.fail = st.calls + 1
	seen, _, err = MirrorArtifacts(ctx, st, account, "sess-keep", sessionDir, "", host, seen)
	if err == nil {
		t.Fatal("want the store error")
	}
	if s := seen[key]; s.Seq != 3 || s.Offset != int64(len(jsonLines(3, 0))) {
		t.Fatalf("stamp after a failed first batch: %+v", s)
	}
	if _, _, err = MirrorArtifacts(ctx, st, account, "sess-keep", sessionDir, "", host, seen); err != nil {
		t.Fatal(err)
	}
	if got := st.seqs(); !reflect.DeepEqual(got, seqRange(0, 5)) {
		t.Fatalf("seqs %v", got)
	}
}

func TestMirrorArtifactsSendsALineOverTheByteLimitAlone(t *testing.T) {
	st := &recordingStore{Store: memsession.New()}
	sessionDir := filepath.Join(t.TempDir(), "s")
	agent := filepath.Join(sessionDir, "subagents", "agent-h.jsonl")
	mkdir(t, filepath.Dir(agent))
	huge := `{"text":"` + strings.Repeat("x", linebatch.MaxBytes) + `"}` + "\n"
	// Two lines of 40% of the limit share a batch; a third does not fit.
	part := `{"text":"` + strings.Repeat("y", linebatch.MaxBytes*2/5) + `"}` + "\n"
	write(t, agent, jsonLines(2, 0)+huge+jsonLines(1, 3)+part+part+part)
	_, counts, err := MirrorArtifacts(context.Background(), st, account, "sess-huge", sessionDir, "", host, nil)
	if err != nil || counts.Subagents != 7 {
		t.Fatalf("pass: %+v %v", counts, err)
	}
	if got := st.sizes(); !reflect.DeepEqual(got, []int{2, 1, 3, 1}) {
		t.Fatalf("store calls: %v, want [2 1 3 1]", got)
	}
	if got := st.seqs(); !reflect.DeepEqual(got, seqRange(0, 7)) {
		t.Fatalf("seqs %v", got)
	}
}

// A subagent line too large to store is counted and passed, and the file is
// stamped as read: it is not sent again.
func TestMirrorArtifactsPassesALineTooLargeToStore(t *testing.T) {
	inner := memsession.New()
	st := linestore.Wrap(sessiontest.WithLineLimit(inner, 4096))
	sessionDir := filepath.Join(t.TempDir(), "s")
	agent := filepath.Join(sessionDir, "subagents", "agent-b.jsonl")
	mkdir(t, filepath.Dir(agent))
	big := `{"text":"` + strings.Repeat("x", 5000) + `"}` + "\n"
	content := jsonLines(1, 0) + big + jsonLines(1, 2)
	write(t, agent, content)
	seen, counts, err := MirrorArtifacts(context.Background(), st, account, "sess-big", sessionDir, "", host, nil)
	if want := (Counts{Subagents: 2, TooLarge: 1, Dirs: 1}); err != nil || counts != want {
		t.Fatalf("pass: %+v %v, want %+v", counts, err, want)
	}
	if s := seen["subagents/agent-b.jsonl"]; s.Seq != 3 || s.Offset != int64(len(content)) || s.Size != int64(len(content)) {
		t.Errorf("stamp = %+v, want the end of the file as line 3", s)
	}
	if _, counts, err = MirrorArtifacts(context.Background(), st, account, "sess-big", sessionDir, "", host, seen); err != nil || counts != (Counts{Dirs: 1}) {
		t.Errorf("a second pass: %+v %v, want nothing", counts, err)
	}
	docs, err := inner.SubagentLines(context.Background(), account, "sess-big", "agent-b")
	if err != nil || len(docs) != 2 || docs[0]["seq"] != 0 || docs[1]["seq"] != 2 {
		t.Errorf("stored: %v, %v; want the lines 0 and 2", docs, err)
	}
}

func TestWatchArtifactsNamesALineTooLargeToStore(t *testing.T) {
	inner := memsession.New()
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	agent := filepath.Join(sessionDir, "subagents", "agent-b.jsonl")
	mkdir(t, filepath.Dir(agent))
	write(t, agent, jsonLines(1, 0)+`{"text":"`+strings.Repeat("secret words ", 500)+`"}`+"\n"+jsonLines(1, 2))
	logs := &lockedBuffer{}
	opts := fast
	opts.Logger = slog.New(slog.NewTextHandler(logs, nil))
	stop := WatchArtifacts("sess-big", sessionDir, "", account, host, linestore.Wrap(sessiontest.WithLineLimit(inner, 4096)), opts)
	defer stop()
	eventually(t, "the other lines", func() bool {
		docs, _ := inner.SubagentLines(context.Background(), account, "sess-big", "agent-b")
		return len(docs) == 2
	})
	eventually(t, "the log", func() bool { return logs.String() != "" })
	out := logs.String()
	for _, want := range []string{"level=WARN", "too large", "session_id=sess-big", "artifact=subagents/agent-b.jsonl", "lines=[1]"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %s: %q", want, out)
		}
	}
	if strings.Count(out, "\n") != 1 || strings.Contains(out, "secret") {
		t.Errorf("log = %q, want one line without the content", out)
	}
}

// The daemon neither reads nor stores a file above the limit, and logs it once.
func TestWatchArtifactsRefusesALargeFileByItsSize(t *testing.T) {
	st := memsession.New()
	sessionDir := filepath.Join(t.TempDir(), "s")
	huge := filepath.Join(sessionDir, "tool-results", "a-huge.txt")
	mkdir(t, filepath.Dir(huge))
	write(t, huge, "")
	if err := errors.Join(os.Truncate(huge, 64<<20), os.Chmod(huge, 0)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(sessionDir, "tool-results", "b.txt"), "b")
	logs := &lockedBuffer{}
	opts := fast
	opts.Logger = slog.New(slog.NewTextHandler(logs, nil))
	stop := WatchArtifacts("sess-huge", sessionDir, "", account, host, st, opts)
	defer stop()
	eventually(t, "the other file", func() bool { return len(blobs(t, st, "sess-huge")) == 1 })
	write(t, filepath.Join(sessionDir, "tool-results", "c.txt"), "c")
	eventually(t, "a later file", func() bool { return len(blobs(t, st, "sess-huge")) == 2 })
	if out := logs.String(); strings.Count(out, "\n") != 1 || !strings.Contains(out, "artifact=tool-results/a-huge.txt") || !strings.Contains(out, "too large") {
		t.Errorf("log = %q, want one line that names the file", out)
	}
}

// The limit is that of the content as it is stored: file history grows by a
// third as base64.
func TestTheLargestFileThatIsRead(t *testing.T) {
	root := t.TempDir()
	sessionDir, history := filepath.Join(root, "s"), filepath.Join(root, "fh")
	want := []string{"file-history/fits", "subagents/fits.meta.json", "tool-results/fits"}
	for path, size := range map[string]int64{
		filepath.Join(sessionDir, "tool-results", "fits"):         session.MaxDocument - 1,
		filepath.Join(sessionDir, "tool-results", "large"):        session.MaxDocument,
		filepath.Join(sessionDir, "subagents", "fits.meta.json"):  session.MaxDocument - 1,
		filepath.Join(sessionDir, "subagents", "large.meta.json"): session.MaxDocument,
		filepath.Join(history, "fits"):                            session.MaxDocument/4*3 - 3,
		filepath.Join(history, "large"):                           session.MaxDocument/4*3 - 2,
	} {
		mkdir(t, filepath.Dir(path))
		write(t, path, "")
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
	}
	seen, counts, err := MirrorArtifacts(context.Background(), memsession.New(), account, "sess-limit", sessionDir, history, host, nil)
	var keys []string
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if counts.Blobs != 3 || !reflect.DeepEqual(keys, want) {
		t.Errorf("stored %v, want %v", keys, want)
	}
	refused := FileErrors(err)
	if len(refused) != 3 {
		t.Fatalf("errors: %v", err)
	}
	for _, fe := range refused {
		if fe.Op != OpStore || !errors.Is(fe, session.ErrTooLarge) || !strings.Contains(fe.Key, "/large") {
			t.Errorf("error: %v", fe)
		}
	}
}

// hooked is a store that calls before ahead of each write, with the subagent
// or the blob's name.
type hooked struct {
	*memsession.Store
	names  []string
	before func(name string)
}

func (h *hooked) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	h.names = append(h.names, lines[0].SubagentID)
	h.before(lines[0].SubagentID)
	return h.Store.UpsertSubagentLines(ctx, lines)
}

func (h *hooked) UpsertBlob(ctx context.Context, b session.Blob) error {
	h.names = append(h.names, b.Name)
	h.before(b.Name)
	return h.Store.UpsertBlob(ctx, b)
}

// Subagent transcripts go first, those with the fewest new bytes ahead, however
// long the part is that was stored before; then the blobs, the smallest ahead.
// A pass that ends before a transcript's turn keeps where that one was.
func TestMirrorArtifactsOrderAndWhatItKeeps(t *testing.T) {
	root := t.TempDir()
	sessionDir, history := filepath.Join(root, "s"), filepath.Join(root, "fh")
	long, short := filepath.Join(sessionDir, "subagents", "a-long.jsonl"), filepath.Join(sessionDir, "subagents", "b-short.jsonl")
	for _, path := range []string{long, history + "/x", sessionDir + "/tool-results/x"} {
		mkdir(t, filepath.Dir(path))
	}
	write(t, long, jsonLines(100, 0))
	ctx, end := context.WithCancel(context.Background())
	defer end()
	st := &hooked{Store: memsession.New(), before: func(string) {}}
	seen, _, err := MirrorArtifacts(ctx, st, account, "sess-order", sessionDir, history, host, nil)
	if err != nil {
		t.Fatal(err)
	}
	was := seen["subagents/a-long.jsonl"]

	appendTo(t, long, jsonLines(5, 100))
	write(t, short, jsonLines(2, 0))
	write(t, filepath.Join(sessionDir, "subagents", "c.meta.json"), "{ }")
	write(t, filepath.Join(sessionDir, "tool-results", "four"), "4444")
	write(t, filepath.Join(history, "one"), "1")
	st.names, st.before = nil, func(string) { end() }
	seen, _, err = MirrorArtifacts(ctx, st, account, "sess-order", sessionDir, history, host, seen)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(st.names, []string{"b-short"}) {
		t.Fatalf("the pass that was ended stored %v, %v; want b-short alone", st.names, err)
	}
	if got := seen["subagents/a-long.jsonl"]; got != was {
		t.Errorf("the transcript that was not begun is at %+v, want %+v", got, was)
	}

	appendTo(t, short, jsonLines(50, 2)) // still the shorter file, now with more new bytes
	st.names, st.before = nil, func(string) {}
	_, counts, err := MirrorArtifacts(context.Background(), st, account, "sess-order", sessionDir, history, host, seen)
	if want := []string{"a-long", "b-short", "one", "c.meta.json", "four"}; err != nil || !reflect.DeepEqual(st.names, want) {
		t.Errorf("stored %v, %v; want %v", st.names, err, want)
	}
	if counts.Subagents != 55 {
		t.Errorf("%d subagent lines, want the 55 new ones", counts.Subagents)
	}
}

// Files that are removed after their folder was listed are as those that were
// gone before: no error, no stamp and, in the daemon, no message.
func TestFilesThatAreGoneAtTheirTurn(t *testing.T) {
	root := t.TempDir()
	sessionDir := filepath.Join(root, "s")
	transcript, blob, huge := filepath.Join(sessionDir, "subagents", "b.jsonl"), filepath.Join(sessionDir, "tool-results", "b"), filepath.Join(sessionDir, "tool-results", "huge")
	mkdir(t, filepath.Dir(transcript))
	mkdir(t, filepath.Dir(blob))
	fill := func() {
		write(t, filepath.Join(sessionDir, "subagents", "a.jsonl"), jsonLines(1, 0))
		write(t, transcript, jsonLines(3, 0))
		write(t, blob, "b")
		write(t, huge, "")
		if err := os.Truncate(huge, session.MaxDocument); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(string) {
		for _, path := range []string{transcript, blob, huge} {
			_ = os.Remove(path)
		}
	}
	fill()
	prev := map[string]FileStamp{"subagents/b.jsonl": {Size: 8, Offset: 8, Seq: 1}}
	seen, _, err := MirrorArtifacts(context.Background(), &hooked{Store: memsession.New(), before: remove}, account, "sess-gone", sessionDir, "", host, prev)
	if _, kept := seen["subagents/a.jsonl"]; err != nil || len(seen) != 1 || !kept {
		t.Errorf("stamps %v, error %v; want a.jsonl alone", seen, err)
	}

	fill()
	logs := &lockedBuffer{}
	opts := fast
	opts.Logger = slog.New(slog.NewTextHandler(logs, nil))
	st := memsession.New()
	stop := WatchArtifacts("sess-gone", sessionDir, "", account, host, &hooked{Store: st, before: remove}, opts)
	eventually(t, "the file that is there", func() bool {
		docs, _ := st.SubagentLines(context.Background(), account, "sess-gone", "a")
		return len(docs) == 1
	})
	stop()
	if out := logs.String(); out != "" {
		t.Errorf("log = %q, want none", out)
	}
}
