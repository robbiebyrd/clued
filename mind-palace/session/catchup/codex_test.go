package catchup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex/codextest"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/limits"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
	"github.com/robbiebyrd/clued/mind-palace/session/restore"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

const (
	codexThread = "01a2b000-0000-7000-8000-000000000001"
	codexChild  = "01a2b000-0000-7000-8000-000000000002"
	codexOther  = "01a2b000-0000-7000-8000-000000000003"
)

// codexServer is a store that behaves as a server at the other end of a line.
type codexServer struct {
	session.Store
	mu     sync.Mutex
	tooOld bool
	// put is called with the size of each write of lines before it is stored,
	// and lost makes the answer to a write get lost after it.
	put  func(ctx context.Context, bytes int) error
	lost func() error
	// lines sees each write of a session's lines before it is stored.
	lines func(ctx context.Context, lines []session.TranscriptLine) error
	// session is called before a session is read.
	session func(ctx context.Context) error
	// model is called before a session's model is set.
	model func(ctx context.Context) error
	// record sees each session record that is sent.
	record func(session.Session)
	calls  map[string]int
	seqs   []int // of all transcript lines sent
}

func newCodexServer() *codexServer {
	return &codexServer{Store: linestore.Wrap(memsession.New()), calls: map[string]int{}}
}

func (s *codexServer) count(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[name]++
	if s.tooOld && name != "session" {
		return &remotesession.ErrServerTooOld{URL: "https://clued.test"}
	}
	return nil
}

func (s *codexServer) write(ctx context.Context, bytes int, store func() error) error {
	if err := s.count("put"); err != nil {
		return err
	}
	if s.put != nil {
		if err := s.put(ctx, bytes); err != nil {
			return err
		}
	}
	if err := store(); err != nil || s.lost == nil {
		return err
	}
	return s.lost()
}

func (s *codexServer) GetSession(ctx context.Context, account, id string) (session.Doc, error) {
	_ = s.count("session")
	if s.session != nil {
		if err := s.session(ctx); err != nil {
			return nil, err
		}
	}
	return s.Store.GetSession(ctx, account, id)
}

func (s *codexServer) UpsertSession(ctx context.Context, in session.Session) error {
	if err := s.count("record"); err != nil {
		return err
	}
	if s.record != nil {
		s.record(in)
	}
	return s.Store.UpsertSession(ctx, in)
}

func (s *codexServer) SetModel(ctx context.Context, account, id, model string, at time.Time) (string, bool, error) {
	if s.model != nil {
		if err := s.model(ctx); err != nil {
			return "", false, err
		}
	}
	return s.Store.SetModel(ctx, account, id, model, at)
}

func (s *codexServer) OriginalLines(ctx context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	if err := s.count("originals"); err != nil {
		return nil, err
	}
	return s.Store.OriginalLines(ctx, q)
}

func (s *codexServer) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	size := 0
	s.mu.Lock()
	for _, l := range lines {
		s.seqs = append(s.seqs, l.Seq)
		size += len(l.Original)
	}
	s.mu.Unlock()
	if s.lines != nil {
		if err := s.lines(ctx, lines); err != nil {
			return err
		}
	}
	return s.write(ctx, size, func() error { return s.Store.UpsertTranscriptLines(ctx, lines) })
}

func (s *codexServer) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	return s.write(ctx, 0, func() error { return s.Store.UpsertSubagentLines(ctx, lines) })
}

// originals is the texts that the server has of a thread, by seq.
func (s *codexServer) originals(t *testing.T, id, subagent string) string {
	t.Helper()
	var b strings.Builder
	for from := 0; ; {
		page, err := s.Store.OriginalLines(context.Background(), session.OriginalQuery{AccountID: account, SessionID: id, SubagentID: subagent, FromSeq: from})
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			return b.String()
		}
		for _, l := range page {
			if l.Seq != from {
				t.Fatalf("line %d of %s is not stored, the next one is %d", from, id, l.Seq)
			}
			b.WriteString(l.Original + "\n")
			from++
		}
	}
}

// codexFixture is a Codex sessions folder and what a relay keeps.
type codexFixture struct {
	t        *testing.T
	st       *codexServer
	root     string
	stateDir string
	c        Codex
	samples  []limits.Input
	left     []string // the sessions that clean noted as excluded
}

func newCodexFixture(t *testing.T) *codexFixture {
	dir := t.TempDir()
	f := &codexFixture{t: t, st: newCodexServer(), root: filepath.Join(dir, "sessions"), stateDir: filepath.Join(dir, "state", "catchup")}
	mkdir(t, f.root)
	f.c = Codex{
		Store: f.st, AccountID: account, Host: &session.HostInfo{Hostname: "h"}, Root: codex.Root(f.root),
		Server: "https://clued.test", StateDir: f.stateDir, Budget: 20 * time.Second,
		Sample: func(_ context.Context, _ session.Store, in limits.Input, _ time.Time) {
			f.samples = append(f.samples, in)
		},
	}
	return f
}

// writesOf is a store that notes each write with the folder that the store is for.
type writesOf struct {
	session.Store
	folder string
	note   func(folder, write string)
}

func (w *writesOf) UpsertSession(ctx context.Context, in session.Session) error {
	w.note(w.folder, "record of "+in.SessionID)
	return w.Store.UpsertSession(ctx, in)
}

func (w *writesOf) SetModel(ctx context.Context, account, id, model string, at time.Time) (string, bool, error) {
	w.note(w.folder, "model "+model)
	return w.Store.SetModel(ctx, account, id, model, at)
}

func (w *writesOf) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	w.note(w.folder, "lines of "+lines[0].SessionID)
	return w.Store.UpsertTranscriptLines(ctx, lines)
}

func (w *writesOf) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	w.note(w.folder, "lines of "+lines[0].SubagentID)
	return w.Store.UpsertSubagentLines(ctx, lines)
}

// storeOfEach is a StoreFor with one store for each folder. One in untold has none.
func storeOfEach(st session.Store, untold map[string]error, note func(folder, write string)) func(context.Context, string) (session.Store, error) {
	stores := map[string]session.Store{}
	return func(_ context.Context, cwd string) (session.Store, error) {
		if err := untold[cwd]; err != nil {
			return nil, err
		}
		if stores[cwd] == nil {
			stores[cwd] = &writesOf{st, cwd, note}
		}
		return stores[cwd], nil
	}
}

// storesFor gives each folder a store of its own over the server. What it returns gives
// what was written since the last call, as "<folder> <write>", each once and sorted. A
// folder in untold has no store.
func (f *codexFixture) storesFor(untold map[string]error) (written func() []string) {
	var notes []string
	note := func(folder, write string) {
		if text := folder + " " + write; !slices.Contains(notes, text) {
			notes = append(notes, text)
		}
	}
	f.c.Store = &writesOf{f.st, "own", note}
	f.c.StoreFor = storeOfEach(f.st, untold, note)
	f.c.Sample = func(_ context.Context, st session.Store, in limits.Input, _ time.Time) {
		note(st.(*writesOf).folder, "sample of "+in.SessionID)
	}
	return func() []string {
		out := notes
		notes = nil
		slices.Sort(out)
		return out
	}
}

// relay is a run for an event that names the paths, as a new process.
func (f *codexFixture) relay(paths ...string) CodexReport {
	c := f.c
	c.Paths = paths
	return c.Run(context.Background())
}

// clean is relay with nothing to note, but that a session was in an excluded
// folder.
func (f *codexFixture) clean(paths ...string) CodexReport {
	f.t.Helper()
	rep := f.relay(paths...)
	rep.Notes = slices.DeleteFunc(rep.Notes, func(note string) bool {
		id, is := strings.CutPrefix(note, "the Codex session ")
		if is {
			f.left = append(f.left, strings.Fields(id)[0])
		}
		return is
	})
	if len(rep.Notes) > 0 {
		f.t.Errorf("notes = %q", rep.Notes)
	}
	return rep
}

func codexName(at, id string) string { return "rollout-2026-12-23T" + at + "-" + id + ".jsonl" }

func (f *codexFixture) write(name, text string) string {
	f.t.Helper()
	path := filepath.Join(f.root, "2026", "12", "23", name)
	write(f.t, path, text)
	return path
}

func (f *codexFixture) same(id, subagent string, texts ...string) {
	f.t.Helper()
	if got, want := f.st.originals(f.t, id, subagent), strings.Join(texts, ""); got != want {
		f.t.Fatalf("%s %s: %d bytes are stored, want %d; they begin with %.200q", id, subagent, len(got), len(want), got)
	}
}

// aged sets the time of a file's last change.
func (f *codexFixture) aged(path string, ago time.Duration) {
	f.t.Helper()
	at := time.Now().Add(-ago)
	if err := os.Chtimes(path, at, at); err != nil {
		f.t.Fatal(err)
	}
}

func (f *codexFixture) loadSession(r *codexRun, id string) codexSessionState {
	f.t.Helper()
	st, err := r.loadSession(id)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

// forgetTries lets the time pass that a file is left alone.
func (f *codexFixture) forgetTries(id string) {
	r := &codexRun{Codex: f.c, rules: shortHash(strings.Join(f.c.ExcludePaths, "\n"))}
	st := f.loadSession(r, id)
	for _, file := range st.Files {
		file.Tried = file.Tried.Add(-time.Hour)
	}
	r.saveSession(id, st)
}

func rollout(thread, root, created, cwd string, n int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"session_id":%q,"timestamp":%q,"cwd":%q}}`+"\n", created, thread, root, created, cwd) +
		codexLines(thread, n)
}

func codexLines(tag string, n int) string { return codexLong(tag, n, 0) }

// codexLong is n lines of about size bytes.
func codexLong(tag string, n, size int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `{"timestamp":"2026-12-23T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"%s %d %s"}]}}`+"\n", tag, i, strings.Repeat("x", size))
	}
	return b.String()
}

func codexTurn(cwd, model string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-23T10:00:00Z","type":"turn_context","payload":{"cwd":%q,"model":%q}}`+"\n", cwd, model)
}

func tokenCount(at time.Time, used int) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":%d},"model_context_window":1000}}}`+"\n", at.UTC().Format(time.RFC3339Nano), used)
}

const created = "2026-12-23T10:00:00Z"

func TestCodexLinesAreSentAsWrittenAndOnce(t *testing.T) {
	f := newCodexFixture(t)
	text := rollout(codexThread, codexThread, created, "/one", 2)
	path := f.write(codexName("10-00-00", codexThread), text+`{"half":`)
	if rep := f.clean(path); rep.Lines != 3 || rep.TooLarge != 0 {
		t.Errorf("report = %+v, want 3 lines", rep)
	}
	f.same(codexThread, "", text)

	// Nothing new: nothing is asked, and nothing sent.
	f.st.calls = map[string]int{}
	if f.clean(path); len(f.st.calls) != 0 {
		t.Errorf("a relay with nothing to send asked the server %v", f.st.calls)
	}

	more := ` 1}` + "\n" + codexTurn("/two", "gpt-a") + codexLines("later", 1)
	appendTo(t, path, more)
	f.clean(path)
	f.same(codexThread, "", text, `{"half":`+more)
	if !slices.Equal(f.st.seqs, []int{0, 1, 2, 3, 4, 5}) {
		t.Errorf("the lines sent are %v, want each once", f.st.seqs)
	}
	lines, err := f.st.TranscriptLines(context.Background(), session.LineQuery{AccountID: account, SessionID: codexThread})
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range lines {
		cwd := "/one"
		if i >= 4 {
			cwd = "/two"
		}
		if l["agent"] != session.AgentCodex || l["cwd"] != nil && l["cwd"] != cwd || l["host"] == nil {
			t.Errorf("line %d = agent %v, cwd %v, host %v", i, l["agent"], l["cwd"], l["host"])
		}
	}
	d, err := f.st.GetSession(context.Background(), account, codexThread)
	if err != nil || d["model"] != "gpt-a" || d["agent"] != session.AgentCodex || len(codex.RecordedFiles(d)) != 1 {
		t.Errorf("session = %v, %v", d, err)
	}
}

// Every file has a place and an offset of its own: a subagent's under its
// session, and the second file of a thread after the first, which is sent to
// its end before it.
func TestCodexFilesOfOneSession(t *testing.T) {
	f := newCodexFixture(t)
	one := rollout(codexThread, codexThread, created, "/w", 3)
	two := rollout(codexThread, codexThread, "2026-12-23T11:00:00Z", "/w", 2)
	sub := rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/w", 2)
	first := f.write(codexName("10-00-00", codexThread), one)
	second := f.write(codexName("11-00-00", codexThread+"_"+codexOther), two)
	child := f.write(codexName("10-00-05", codexChild), sub)
	for _, p := range []string{first, second, child} {
		f.aged(p, 48*time.Hour) // only the event brings them
	}
	f.clean(second)
	f.same(codexThread, "", one, two)
	f.clean(second, child) // as a SubagentStop names them
	f.same(codexThread, codexChild, sub)

	appendTo(t, child, codexLines("later", 1))
	appendTo(t, second, codexLines("later", 2))
	f.clean(child, second)
	f.same(codexThread, "", one, two, codexLines("later", 2))
	f.same(codexThread, codexChild, sub, codexLines("later", 1))
	st, _ := (&codexRun{Codex: f.c, rules: shortHash("")}).loadFolder()
	if st.Since.IsZero() {
		t.Error("no time is kept")
	}
	files := f.loadSession(&codexRun{Codex: f.c, rules: shortHash("")}, codexThread).Files
	for path, text := range map[string]string{first: one, second: two + codexLines("later", 2), child: sub + codexLines("later", 1)} {
		rel, _ := filepath.Rel(f.root, path)
		if files[rel] == nil || files[rel].Offset != int64(len(text)) {
			t.Errorf("%s: state = %+v, want the offset %d", rel, files[rel], len(text))
		}
	}
}

// What the server did not confirm is sent again, from the same offset.
func TestCodexOffsetStaysWithoutTheServersWord(t *testing.T) {
	f := newCodexFixture(t)
	text := rollout(codexThread, codexThread, created, "/w", 3)
	path := f.write(codexName("10-00-00", codexThread), text)
	f.clean(path)
	appendTo(t, path, codexLines("later", 2))
	f.st.lost = func() error { return fmt.Errorf("%w: 1 of 2", session.ErrOriginalsNotStored) }
	for range 2 {
		if rep := f.relay(path); len(rep.Notes) != 1 || rep.Lines != 0 || !strings.Contains(rep.Notes[0], "1 of 2") {
			t.Fatalf("report = %+v, want one note", rep)
		}
		rel, _ := filepath.Rel(f.root, path)
		if at := f.loadSession(&codexRun{Codex: f.c, rules: shortHash("")}, codexThread).Files[rel]; at.Offset != int64(len(text)) || at.Done {
			t.Fatalf("offset = %d (done %v), want %d", at.Offset, at.Done, len(text))
		}
	}
	f.st.lost, f.st.seqs = nil, nil
	f.clean(path)
	f.same(codexThread, "", text, codexLines("later", 2))
	if !slices.Equal(f.st.seqs, []int{4, 5}) {
		t.Errorf("sent again: %v, want the two lines", f.st.seqs)
	}
}

// An old server gets nothing at all. That is noted once, each run asks again,
// and an upgraded server gets all that changed since the first run.
func TestCodexAnOldServerGetsNothing(t *testing.T) {
	f := newCodexFixture(t)
	f.st.tooOld = true
	named, other := rollout(codexThread, codexThread, created, "/w", 2), rollout(codexOther, codexOther, created, "/w", 2)
	path := f.write(codexName("10-00-00", codexThread), named)
	aside := f.write(codexName("10-00-01", codexOther), other)
	f.aged(aside, 23*time.Hour)
	rep := f.relay(path)
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "transcriptLines") || !strings.Contains(rep.Notes[0], "https://clued.test") || rep.Lines != 0 {
		t.Fatalf("report = %+v, want one note", rep)
	}
	for range 2 {
		f.st.calls = map[string]int{}
		f.clean(path)
		if f.st.calls["originals"] != 1 || len(f.st.calls) != 1 {
			t.Errorf("a later run asked %v, want once and nothing else", f.st.calls)
		}
	}
	if len(f.st.seqs) != 0 || f.st.calls["put"] != 0 || f.st.calls["record"] != 0 {
		t.Errorf("the old server was sent %v, %v", f.st.seqs, f.st.calls)
	}
	if _, err := f.st.GetSession(context.Background(), account, codexThread); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("it has a session: %v", err)
	}
	// The first run was some days ago.
	r := &codexRun{Codex: f.c}
	r.updateFolder(func(st *codexState) { st.Since = st.Since.Add(-72 * time.Hour) })
	f.aged(aside, 90*time.Hour)

	f.st.tooOld = false
	f.clean()
	f.same(codexThread, "", named)
	f.same(codexOther, "", other)

	// After a rollback it is noted again.
	f.st.tooOld = true
	appendTo(t, path, codexLines("later", 1))
	if rep := f.relay(path); len(rep.Notes) != 1 {
		t.Errorf("notes after a rollback = %q", rep.Notes)
	}
}

// Files that no event names are sent when they changed since the last run.
func TestCodexFilesNewerThanTheLastRunAreSent(t *testing.T) {
	f := newCodexFixture(t)
	old, recent := rollout(codexThread, codexThread, created, "/w", 1), rollout(codexOther, codexOther, created, "/w", 1)
	tooOld := f.write(codexName("10-00-00", codexThread), old)
	f.aged(tooOld, 25*time.Hour)
	path := f.write(codexName("10-00-01", codexOther), recent)
	f.aged(path, 23*time.Hour)
	f.clean()
	f.same(codexThread, "", "")
	f.same(codexOther, "", recent)

	// The last run is long ago, and what changed since is older than a day.
	r := &codexRun{Codex: f.c}
	r.updateFolder(func(st *codexState) { st.Since = st.Since.Add(-72 * time.Hour) })
	f.clean()
	f.same(codexThread, "", old)

	st, _ := r.loadFolder()
	if ago := time.Since(st.Since); ago > time.Minute {
		t.Errorf("the state is of %v ago, want this run", ago)
	}
	appendTo(t, path, codexLines("later", 1))
	f.clean()
	f.same(codexOther, "", recent, codexLines("later", 1))
}

// backlog is a session of n subagent files that changed one after the other,
// the first one ago, and the state of a run that sent them all. Each has pad
// bytes more in the state.
func (f *codexFixture) backlog(n, pad int, ago time.Duration) {
	f.t.Helper()
	mkdir(f.t, f.stateDir)
	r := &codexRun{Codex: f.c, rules: shortHash("")}
	st := f.loadSession(r, codexThread)
	for i := range n {
		id := fmt.Sprintf("01a2b000-0000-7000-8000-1%011d", i)
		path := f.write(codexName(fmt.Sprintf("10-%02d-%02d", i/60, i%60), id), rollout(id, codexThread, created, "/w", 1))
		f.aged(path, ago-time.Duration(i)*time.Second)
		rel, err := f.c.Root.Rel(path)
		if err != nil {
			f.t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			f.t.Fatal(err)
		}
		file := &codexFile{Rollout: *codex.NewRollout(rel), Size: info.Size(), ModTime: info.ModTime(), Done: true, Tried: time.Now()}
		file.Meta.Cwd = strings.Repeat("d", pad)
		st.Files[rel] = file
	}
	r.saveSession(codexThread, st)
}

// The state of a session names all its files. A sweep that read it for each of
// them would have no time left to send one.
func TestCodexASessionOfManyFilesDoesNotHoldTheSweep(t *testing.T) {
	f := newCodexFixture(t)
	f.backlog(400, 12<<10, 2*time.Hour)
	text := rollout(codexOther, codexOther, created, "/w", 1)
	f.write(codexName("11-00-00", codexOther), text)
	from := time.Now()
	f.loadSession(&codexRun{Codex: f.c, rules: shortHash("")}, codexThread)
	f.c.Budget = 100 * time.Since(from) // a read for each file would take 400 times as long
	f.clean()
	f.same(codexOther, "", text)
}

// A sweep whose time is over before it tried a file says so, and leaves every
// file that it did not look at for the next one.
func TestCodexASweepWithoutTimeIsNoted(t *testing.T) {
	f := newCodexFixture(t)
	mkdir(t, f.stateDir)
	path := f.write(codexName("10-00-00", codexThread), `{"no end`)
	f.aged(path, 2*time.Hour)
	r := &codexRun{Codex: f.c, rules: shortHash(""), now: time.Now, deadline: time.Now()}
	r.sweep(context.Background())
	if len(r.rep.Notes) != 1 || !strings.Contains(r.rep.Notes[0], "before a changed file was tried") {
		t.Errorf("notes = %q", r.rep.Notes)
	}
	if st, _ := r.loadFolder(); time.Since(st.Since) < 2*time.Hour {
		t.Errorf("since = %v passes a file that was not looked at", st.Since)
	}
	f.clean()
	r = &codexRun{Codex: f.c, rules: shortHash(""), now: time.Now, deadline: time.Now()}
	r.sweep(context.Background())
	if len(r.rep.Notes) != 0 {
		t.Errorf("notes = %q with nothing left to do", r.rep.Notes)
	}
}

// A full state no longer names the files that changed first. They are looked
// at after the others, not again before them in each run.
func TestCodexFilesThatAFullStateDroppedComeLast(t *testing.T) {
	f := newCodexFixture(t)
	f.backlog(maxCodexFiles+20, 0, 3*time.Hour)
	const recent = "01a2b000-0000-7000-8000-200000000000"
	text := rollout(recent, codexThread, created, "/w", 1)
	f.write(codexName("11-00-00", recent), text)
	var first string
	f.st.record = func(in session.Session) {
		if n := len(in.RolloutFiles); first == "" && n > 0 {
			first = in.RolloutFiles[n-1].ThreadID
		}
	}
	f.clean()
	if first != recent {
		t.Errorf("the first file tried is of %q, want the one that is new", first)
	}
}

// slowPut is a line that takes the bytes at a rate per second.
func slowPut(rate int) func(context.Context, int) error {
	return func(ctx context.Context, bytes int) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(bytes) * time.Second / time.Duration(rate)):
			return nil
		}
	}
}

// A large old rollout takes many runs. The session of the event comes first in
// each, every run gets further, and none goes on much longer than it may.
func TestCodexALargeRolloutIsSentInSteps(t *testing.T) {
	f := newCodexFixture(t)
	f.c.Budget = 300 * time.Millisecond
	f.st.put = slowPut(1 << 20)
	large := rollout(codexOther, codexOther, created, "/w", 0) + codexLong("old", 300, 5000)
	f.write(codexName("09-00-00", codexOther), large)
	text := rollout(codexThread, codexThread, created, "/w", 1)
	path := f.write(codexName("10-00-00", codexThread), text)
	runs := 0
	for ; ; runs++ {
		if runs == 60 {
			t.Fatalf("%d runs were not enough", runs)
		}
		more := codexLines(fmt.Sprint("now ", runs), 1)
		text += more
		appendTo(t, path, more)
		began := time.Now()
		f.relay(path)
		if took := time.Since(began); took > 2*time.Second {
			t.Fatalf("run %d took %v", runs, took)
		}
		f.same(codexThread, "", text)
		if len(f.st.originals(t, codexOther, "")) == len(large) {
			break
		}
	}
	f.same(codexOther, "", large)
	if runs < 3 {
		t.Errorf("%d runs sent all: the test does not test steps", runs)
	}
}

// Two large old files take turns.
func TestCodexLargeRolloutsTakeTurns(t *testing.T) {
	f := newCodexFixture(t)
	f.c.Budget = 200 * time.Millisecond
	f.st.put = slowPut(1 << 20)
	for i, id := range []string{codexThread, codexOther} {
		f.aged(f.write(codexName("09-00-00", id), rollout(id, id, created, "/w", 0)+codexLong("old", 400, 5000)), time.Duration(5-i)*time.Hour)
	}
	for range 6 {
		f.relay()
	}
	for _, id := range []string{codexThread, codexOther} {
		if n := len(f.st.originals(t, id, "")); n < 5000 {
			t.Errorf("%d bytes of %s are stored", n, id)
		}
	}
}

// On a line so slow that the first batch does not get through in one run, the
// batches become smaller until one does.
func TestCodexABatchThatIsTooLargeForTheTimeBecomesSmaller(t *testing.T) {
	f := newCodexFixture(t)
	f.c.Budget = 1200 * time.Millisecond
	f.st.put = slowPut(200 << 10)
	text := rollout(codexThread, codexThread, created, "/w", 0) + codexLong("a", 120, 5000)
	path := f.write(codexName("10-00-00", codexThread), text)
	for range 12 {
		f.relay(path)
		if len(f.st.originals(t, codexThread, "")) == len(text) {
			return
		}
	}
	t.Errorf("%d of %d bytes are stored after 12 runs", len(f.st.originals(t, codexThread, "")), len(text))
}

// A run can be ended after the server stored a batch and before it is known.
// The next one goes on from there without a search for the file's place.
func TestCodexAnAnswerThatIsLostCostsNoLine(t *testing.T) {
	f := newCodexFixture(t)
	text := rollout(codexThread, codexThread, created, "/w", 1500)
	path := f.write(codexName("10-00-00", codexThread), text)
	f.c.Sample = nil
	n := 0
	f.st.lost = func() error {
		if n++; n%2 == 0 {
			return context.DeadlineExceeded
		}
		return nil
	}
	for i := range 12 {
		f.st.calls = map[string]int{}
		f.relay(path)
		if i > 0 && f.st.calls["originals"] > 1 {
			t.Errorf("run %d asked for stored lines %d times", i, f.st.calls["originals"])
		}
	}
	f.same(codexThread, "", text)
	d, _ := f.st.GetSession(context.Background(), account, codexThread)
	if got, _ := f.st.CountTranscriptLines(context.Background(), account, codexThread); got != 1501 || len(codex.RecordedFiles(d)) != 1 {
		t.Errorf("%d lines and %d files are stored", got, len(codex.RecordedFiles(d)))
	}
}

// The wait after a failure begins when the try ends, so that a slow one is not
// made again by the same run.
func TestCodexASlowFailureIsNotTriedAgainAtOnce(t *testing.T) {
	f := newCodexFixture(t)
	path := f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/w", 5))
	f.c.Budget = time.Minute
	f.st.put = func(context.Context, int) error {
		time.Sleep(2100 * time.Millisecond)
		return errors.New("the server failed")
	}
	f.relay(path)
	if n := f.st.calls["put"]; n != 1 {
		t.Errorf("one run sent the lines %d times", n)
	}
}

// Relays of several events run at once, while Codex writes.
func TestCodexRelaysAtOnceLoseAndDoubleNothing(t *testing.T) {
	f := newCodexFixture(t)
	var mu sync.Mutex
	var sampled []time.Time
	f.c.Sample = func(_ context.Context, _ session.Store, _ limits.Input, at time.Time) {
		mu.Lock()
		defer mu.Unlock()
		sampled = append(sampled, at)
	}
	texts := map[string]string{}
	paths := map[string]string{}
	for i, id := range []string{codexThread, codexChild, codexOther} {
		root := id
		if id == codexChild {
			root = codexThread
		}
		texts[id] = rollout(id, root, created, "/w", 1)
		paths[id] = f.write(codexName(fmt.Sprintf("10-00-0%d", i), id), texts[id])
	}
	var wg sync.WaitGroup
	for i := range 40 {
		for _, id := range []string{codexThread, codexChild, codexOther} {
			more := codexLines(fmt.Sprint(i), 3) + tokenCount(time.Now(), i+1)
			texts[id] += more
			appendTo(t, paths[id], more)
			wg.Add(1)
			go func() {
				defer wg.Done()
				if rep := f.relay(paths[id]); len(rep.Notes) > 0 {
					t.Errorf("notes = %q", rep.Notes)
				}
			}()
		}
	}
	wg.Wait()
	f.clean(paths[codexThread], paths[codexChild], paths[codexOther])
	f.same(codexThread, "", texts[codexThread])
	f.same(codexThread, codexChild, texts[codexChild])
	f.same(codexOther, "", texts[codexOther])
	seen := map[int]int{}
	for _, seq := range f.st.seqs {
		seen[seq]++
	}
	for seq, n := range seen { // two threads have each seq
		if n > 2 {
			t.Errorf("line %d was sent %d times", seq, n)
		}
	}
	slices.SortFunc(sampled, time.Time.Compare)
	if n := len(slices.CompactFunc(slices.Clone(sampled), time.Time.Equal)); n != len(sampled) || n == 0 {
		t.Errorf("%d samples are of %d lines", len(sampled), n)
	}
}

// One run holds a session. Another waits for it, and gives up in time.
func TestCodexASessionThatIsHeld(t *testing.T) {
	f := newCodexFixture(t)
	text := rollout(codexThread, codexThread, created, "/w", 1)
	path := f.write(codexName("10-00-00", codexThread), text)
	other := rollout(codexOther, codexOther, created, "/w", 1)
	f.write(codexName("10-00-01", codexOther), other)
	mkdir(t, f.stateDir)
	r := &codexRun{Codex: f.c}
	release, held, err := statefile.TryLock(r.lockPath(codexThread))
	if err != nil || held {
		t.Fatal(held, err)
	}
	f.c.Budget = 100 * time.Millisecond
	began := time.Now()
	f.clean(path)
	if took := time.Since(began); took > time.Second {
		t.Errorf("the run waited %v", took)
	}
	f.same(codexThread, "", "")
	f.c.Budget = 10 * time.Second
	f.clean() // the sweep does not wait, and leaves the session for later
	f.same(codexOther, "", other)
	go func() { time.Sleep(100 * time.Millisecond); release() }()
	f.clean(path)
	f.same(codexThread, "", text)
}

// byName is a rule that can always tell.
func byName(covers func(folder string) bool) *codex.FolderRule {
	return &codex.FolderRule{Judge: func(_ context.Context, folder string) (bool, error) { return covers(folder), nil }}
}

// An excluded folder ends the session for good, also in another process and
// for the session's other files, and nothing of the batch with it is sent.
func TestCodexExcludedFolders(t *testing.T) {
	f := newCodexFixture(t)
	f.c.ExcludePaths = []string{"/secret"}
	f.c.Excluded = byName(func(dir string) bool { return dir == "/secret" })
	text := rollout(codexThread, codexThread, created, "/w", 1)
	path := f.write(codexName("10-00-00", codexThread), text)
	f.clean(path)
	child := f.write(codexName("10-00-05", codexChild), rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/w", 1)+codexTurn("/secret", "m"))
	f.clean(child)
	for range 2 {
		appendTo(t, path, codexTurn("/w", "m")+codexLines("the helper's answer", 1))
		f.clean(path, child)
	}
	f.same(codexThread, "", text)
	f.same(codexThread, codexChild, "")
	alone := f.write(codexName("10-00-06", codexOther), rollout(codexOther, codexOther, created, "/secret", 1))
	f.clean(alone)
	if _, err := f.st.GetSession(context.Background(), account, codexOther); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("a session of an excluded folder is stored: %v", err)
	}
	for name, raw := range f.states() {
		if strings.Contains(raw, "secret") {
			t.Errorf("%s names the excluded folder: %s", name, raw)
		}
	}

	// A folder that is excluded later counts for what is stored in part.
	g := newCodexFixture(t)
	path = g.write(codexName("10-00-00", codexThread), text)
	g.clean(path)
	g.c.ExcludePaths, g.c.Excluded = []string{"/w"}, byName(func(dir string) bool { return dir == "/w" })
	appendTo(t, path, codexTurn("/elsewhere", "m"))
	g.clean(path)
	g.same(codexThread, "", text)
}

// session restore writes files that the relay sent before, with their bytes or
// with the marks of redaction. As with the daemon, nothing is sent twice or
// noted, also when the relay's state is lost, and what Codex adds is sent.
func TestCodexARestoredFileIsNoNews(t *testing.T) {
	const secret = "sk-abcdefghijklmnopqrstuvwx"
	for name, folder := range map[string]string{"as written": "/work", "masked": "/work/" + secret} {
		for _, known := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, state %v", name, known), func(t *testing.T) {
				f := newCodexFixture(t)
				masks, _ := redact.New(nil)
				f.st.Store = redact.Wrap(f.st.Store, masks, nil)
				text := rollout(codexThread, codexThread, created, folder, 3)
				stored := strings.ReplaceAll(text, secret, "[REDACTED:api-key]")
				path := f.write(codexName("10-00-00", codexThread), text)
				f.clean(path)
				f.same(codexThread, "", stored)
				before, err := f.st.GetSession(context.Background(), account, codexThread)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if !known {
					if err := os.RemoveAll(f.stateDir); err != nil {
						t.Fatal(err)
					}
				}
				res, err := restore.Session(context.Background(), f.st, account, restore.Args{SessionID: codexThread, CodexSessionsDir: f.root}, "")
				if err != nil || res.FilesWritten != 1 {
					t.Fatalf("%+v, %v", res, err)
				}
				f.st.seqs = nil
				f.clean(path)
				f.clean()
				if len(f.st.seqs) != 0 {
					t.Errorf("the lines %v are sent again", f.st.seqs)
				}
				after, err := f.st.GetSession(context.Background(), account, codexThread)
				if err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"last_seen", "rollout_files", "transcript_path", "cwd"} {
					if !reflect.DeepEqual(before[key], after[key]) {
						t.Errorf("%s = %v, was %v", key, after[key], before[key])
					}
				}
				more := codexLines("resumed", 2)
				appendTo(t, path, more)
				f.clean(path)
				f.same(codexThread, "", stored, more)
				if !slices.Equal(f.st.seqs, []int{4, 5}) {
					t.Errorf("the lines %v are sent, want the two new ones", f.st.seqs)
				}
			})
		}
	}
}

// secretFixture is a relay that excludes /secret, with a session that it sent.
func secretFixture(t *testing.T) (f *codexFixture, path, text string) {
	f = newCodexFixture(t)
	f.c.ExcludePaths = []string{"/secret"}
	f.c.Excluded = byName(func(dir string) bool { return dir == "/secret" })
	text = rollout(codexThread, codexThread, created, "/w", 1)
	path = f.write(codexName("10-00-00", codexThread), text)
	f.clean(path)
	return f, path, text
}

// A file that came after the last run can say that the session is in an
// excluded folder. No new line of another file goes out before it was looked
// at, whether the event names it or not.
func TestCodexAnExcludedFileIsFoundBeforeNewLinesAreSent(t *testing.T) {
	for name, hidden := range map[string]string{
		"first line": rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/secret", 1),
		"later":      rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/w", 1) + codexTurn("/secret", "m"),
	} {
		for _, named := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, named %v", name, named), func(t *testing.T) {
				f, path, text := secretFixture(t)
				appendTo(t, path, codexLines("the helper's answer", 1))
				child := f.write(codexName("10-00-05", codexChild), hidden)
				if named {
					f.clean(path, child)
				} else {
					f.clean(path)
				}
				f.clean(path)
				f.same(codexThread, "", text)
				f.same(codexThread, codexChild, "")
			})
		}
	}
	t.Run("a file that was looked at before", func(t *testing.T) {
		f, path, text := secretFixture(t)
		sub := rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/w", 3)
		child := f.write(codexName("10-00-05", codexChild), sub)
		f.clean(path, child)
		// Written anew, and longer: the folder is before the part that was read.
		write(t, child, rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/secret", 9))
		appendTo(t, path, codexLines("the helper's answer", 1))
		f.clean(path)
		f.same(codexThread, "", text)
		f.same(codexThread, codexChild, sub)
	})
}

// A command that ran in an excluded folder ends the session, as a turn there
// does: each hook is a new process, so the state has to say it, and when the
// state is lost the look through the file finds it again.
func TestCodexACommandInAnExcludedFolderEndsTheSession(t *testing.T) {
	for name, secret := range codextest.SecretLines {
		for _, sub := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, subagent %v", name, sub), func(t *testing.T) {
				f := newCodexFixture(t)
				f.c.ExcludePaths = []string{"/secret"}
				f.c.Excluded = redact.FolderRule(f.c.ExcludePaths)
				run := func(paths ...string) {
					t.Helper()
					var err error
					// A new process has a store of its own.
					if f.c.Store, err = redact.FromConfig(f.st, session.Config{ExcludePaths: f.c.ExcludePaths}); err != nil {
						t.Fatal(err)
					}
					f.clean(paths...)
				}
				text := rollout(codexThread, codexThread, created, "/w", 1)
				path := f.write(codexName("10-00-00", codexThread), text)
				in, subText := path, ""
				if sub {
					subText = rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/w", 1)
					in = f.write(codexName("10-00-05", codexChild), subText)
				}
				run(path, in)
				f.same(codexThread, "", text)
				appendTo(t, in, codexLines("before", 1)+secret)
				run(in)
				appendTo(t, in, codexLines("the answer quotes the file", 1))
				run(in)
				if f.states()["codex-"+shortHash(codexThread)+"-excluded.json"] == "" {
					t.Error("the state does not say that the session is excluded")
				}
				if !slices.Equal(f.left, []string{codexThread}) {
					t.Errorf("noted as excluded: %q, want the session once", f.left)
				}
				if err := os.RemoveAll(f.stateDir); err != nil {
					t.Fatal(err)
				}
				appendTo(t, path, codexLines("more", 1))
				run(path, in)
				run(path, in)
				f.same(codexThread, "", text)
				f.same(codexThread, codexChild, subText)
			})
		}
	}
}

// A hook can find that the session was in an excluded folder while another one
// sends its lines. That one ends after the batch that is on its way.
func TestCodexARunEndsWhenAnotherOneFindsAnExcludedFolder(t *testing.T) {
	f, path, _ := secretFixture(t)
	appendTo(t, path, tokenCount(time.Now(), 100)+codexLong("more", 400, 4096))
	f.st.put = func(context.Context, int) error {
		if f.st.calls["put"] > 2 { // the first two are the fixture's
			event := session.Doc{"session_id": codexThread, "clued_agent": "codex", "cwd": "/secret"}
			if _, err := f.c.MayStore(context.Background(), event); !errors.Is(err, codex.ErrExcluded) {
				t.Errorf("MayStore = %v", err)
			}
		}
		return nil
	}
	f.relay(path)
	stored := f.st.originals(t, codexThread, "")
	if n := strings.Count(stored, "more"); n == 0 || n > 200 {
		t.Errorf("%d of 400 lines are sent, want those of one batch", n)
	}
	if len(f.samples) != 0 {
		t.Errorf("samples = %+v", f.samples)
	}
	f.onlyExcluded(codexThread)
	f.st.put = nil
	f.clean(path)
	f.same(codexThread, "", stored)
}

// onlyExcluded says that the state has nothing of the session but that it was
// in an excluded folder.
func (f *codexFixture) onlyExcluded(id string) {
	f.t.Helper()
	var names []string
	for name := range f.states() {
		if strings.HasPrefix(name, "codex-"+shortHash(id)) && !strings.HasSuffix(name, ".lock") {
			names = append(names, name)
		}
	}
	if want := []string{"codex-" + shortHash(id) + "-excluded.json"}; !slices.Equal(names, want) {
		f.t.Errorf("the state has %q, want %q", names, want)
	}
}

// An event says that the session was in an excluded folder. The next run removes
// what the state had of it, whether its event names a file or not.
func TestCodexTheStateOfAnExcludedSessionGoes(t *testing.T) {
	for _, named := range []bool{true, false} {
		f, path, _ := secretFixture(t)
		event := session.Doc{"session_id": codexThread, "clued_agent": "codex", "cwd": "/secret"}
		if _, err := f.c.MayStore(context.Background(), event); !errors.Is(err, codex.ErrExcluded) {
			t.Fatalf("MayStore = %v", err)
		}
		appendTo(t, path, codexLines("more", 1))
		if named {
			f.clean(path)
		} else {
			f.clean()
		}
		f.onlyExcluded(codexThread)
	}
}

// A look that ends with its time goes on there at the next event, also when no
// run follows it.
func TestCodexALookThatIsCutOffGoesOn(t *testing.T) {
	f, path, _ := secretFixture(t)
	f.c.Excluded = byName(func(dir string) bool { time.Sleep(5 * time.Millisecond); return dir == "/secret" })
	appendTo(t, path, strings.Repeat(codexTurn("/w", "m"), 60))
	event := session.Doc{"session_id": codexThread, "clued_agent": "codex", "cwd": "/w", "transcript_path": path}
	n := 0
	for ; n < 40; n++ {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, err := f.c.MayStore(ctx, event)
		cancel()
		if err == nil {
			break
		}
	}
	if n == 0 || n == 40 {
		t.Errorf("told after %d looks that were cut off", n)
	}
}

// The folder goes away while a run sends. What it had not come to is sent when
// the folder is back.
func TestCodexAFolderThatGoesAwayDuringASweep(t *testing.T) {
	f := newCodexFixture(t)
	f.clean()
	one, two := rollout(codexThread, codexThread, created, "/w", 1), rollout(codexOther, codexOther, created, "/w", 1)
	f.aged(f.write(codexName("10-00-00", codexThread), one), 2*time.Hour)
	f.aged(f.write(codexName("10-00-01", codexOther), two), time.Hour)
	f.st.lines = func(context.Context, []session.TranscriptLine) error {
		f.st.lines = nil
		return os.Rename(f.root, f.root+".away")
	}
	f.relay()
	f.same(codexOther, "", "")
	if err := os.Rename(f.root+".away", f.root); err != nil {
		t.Fatal(err)
	}
	f.clean()
	f.same(codexThread, "", one)
	f.same(codexOther, "", two)
}

// away has the sessions folder go away while the next session is read, or another
// one take its place, and returns what brings it back.
func (f *codexFixture) away(replaced bool) (back func()) {
	f.st.session = func(context.Context) error {
		f.st.session = nil
		err := os.Rename(f.root, f.root+".away")
		if replaced {
			err = errors.Join(err, os.Mkdir(f.root, 0o700))
		}
		return err
	}
	return func() {
		f.t.Helper()
		if replaced {
			if err := os.Remove(f.root); err != nil {
				f.t.Fatal(err)
			}
		}
		if err := os.Rename(f.root+".away", f.root); err != nil {
			f.t.Fatal(err)
		}
	}
}

// A file that is open while the folder goes away gets no place then: the files
// before it in its thread are not there to be seen.
func TestCodexNoPlaceWithoutTheFolder(t *testing.T) {
	for _, excludes := range []bool{false, true} { // then the folder is listed before it goes
		for _, replaced := range []bool{false, true} {
			t.Run(fmt.Sprintf("excludePaths %v, replaced %v", excludes, replaced), func(t *testing.T) {
				f := newCodexFixture(t)
				if excludes {
					f.c.Excluded = byName(func(string) bool { return false })
				}
				one, two := rollout(codexThread, codexThread, created, "/w", 2), rollout(codexThread, codexThread, "2026-12-23T11:00:00Z", "/w", 1)
				f.write(codexName("10-00-00", codexThread), one)
				second := f.write(codexName("11-00-00", codexThread+"_"+codexOther), two)
				back := f.away(replaced)
				f.relay(second)
				back()
				f.same(codexThread, "", "")
				f.clean(second)
				f.same(codexThread, "", one, two)
			})
		}
	}
}

// Nor is anything sent then of a session of which another file can say that it was
// in an excluded folder.
func TestCodexNothingIsSentWithoutTheFolder(t *testing.T) {
	for _, listed := range []bool{false, true} {
		for _, replaced := range []bool{false, true} {
			t.Run(fmt.Sprintf("listed before %v, replaced %v", listed, replaced), func(t *testing.T) {
				f, path, text := secretFixture(t)
				f.write(codexName("10-00-05", codexChild), rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/secret", 1))
				appendTo(t, path, codexLines("private", 1))
				f.aged(path, time.Hour)
				r := f.c.run()
				if listed {
					if _, err := r.Files(time.Time{}); err != nil {
						t.Fatal(err)
					}
				}
				rel := mustRel(t, f, path)
				back := f.away(replaced)
				if r.file(context.Background(), rel, true) {
					t.Error("the file counts as sent")
				}
				back()
				f.same(codexThread, "", text)
				f.clean(path)
				f.same(codexThread, "", text)
				if !slices.Equal(f.left, []string{codexThread}) {
					t.Errorf("noted as excluded: %q", f.left)
				}
			})
		}
	}
}

// Another hook finds the excluded folder before this one sends anything: nothing
// goes out, the record of a new session neither.
func TestCodexNothingIsSentOnceAnotherHookFoundTheFolder(t *testing.T) {
	for _, known := range []bool{true, false} {
		t.Run(fmt.Sprintf("known %v", known), func(t *testing.T) {
			f, path, text := secretFixture(t)
			id := codexThread
			if known {
				appendTo(t, path, codexLines("private", 3))
			} else {
				id, text = codexOther, ""
				path = f.write(codexName("10-00-01", id), rollout(id, id, created, "/w", 1))
			}
			f.st.session = func(context.Context) error {
				f.st.session = nil
				event := session.Doc{"session_id": id, "clued_agent": "codex", "cwd": "/secret"}
				if _, err := f.c.MayStore(context.Background(), event); !errors.Is(err, codex.ErrExcluded) {
					t.Errorf("MayStore = %v", err)
				}
				return nil
			}
			f.clean(path)
			f.same(id, "", text)
			if _, err := f.st.Store.GetSession(context.Background(), account, id); !known && !errors.Is(err, session.ErrNotFound) {
				t.Errorf("the session has a record: %v", err)
			}
			f.onlyExcluded(id)
		})
	}
}

// A file that is gone when its turn comes is not done, also when it was at the last
// run.
func TestCodexAFileThatGoesBeforeItIsReadIsNotDone(t *testing.T) {
	f := newCodexFixture(t)
	path := f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/w", 1))
	f.clean(path)
	appendTo(t, path, codexLines("more", 1))
	rel := mustRel(t, f, path)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.root, f.root+".away"); err != nil {
		t.Fatal(err)
	}
	if f.c.run().send(context.Background(), rel, codexThread, info, false) {
		t.Error("the file counts as sent")
	}
}

// The first look of a machine can be cut off too, before there is any state.
func TestCodexTheFirstLookIsKept(t *testing.T) {
	f := newCodexFixture(t)
	f.c.ExcludePaths = []string{"/secret"}
	f.c.Excluded = byName(func(dir string) bool { time.Sleep(5 * time.Millisecond); return dir == "/secret" })
	path := f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/w", 0)+strings.Repeat(codexTurn("/w", "m"), 200))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	rep, err := f.c.MayStore(ctx, session.Doc{"session_id": codexThread, "clued_agent": "codex", "cwd": "/w", "transcript_path": path})
	if err == nil || len(rep.Notes) != 0 {
		t.Errorf("err = %v, notes = %q", err, rep.Notes)
	}
	if looked := f.c.run().loadLooked(codexThread); looked[mustRel(t, f, path)].Offset == 0 {
		t.Errorf("looked = %+v", looked)
	}
}

// A long try gives a file back while a run sends another one, which then needs a
// long try itself. The run does not forget the first.
func TestCodexAFileThatIsGivenBackDuringASweep(t *testing.T) {
	f, path, text, more := blocked(t)
	f.aged(path, 2*time.Hour)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	rel := mustRel(t, f, path)
	(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) { st.Slow[rel].ModTime = info.ModTime() })
	two := rollout(codexOther, codexOther, created, "/w", 1)
	other := f.write(codexName("10-00-01", codexOther), two)
	f.st.lines, f.c.Budget = nil, 20*time.Second
	f.clean()
	f.same(codexOther, "", two)
	long, tries := codexLong("LONG", 1, codexMinChunk), 0
	appendTo(t, other, long)
	f.st.lines = func(ctx context.Context, _ []session.TranscriptLine) error {
		if tries++; tries == codexCuts {
			(&codexRun{Codex: f.c}).notSlow(rel)
		}
		<-ctx.Done()
		return ctx.Err()
	}
	f.c.Budget = 200 * time.Millisecond
	for i := 0; i < 20 && tries < codexCuts; i++ {
		f.relay()
	}
	if st := f.folder(); len(st.Slow) != 1 || st.Slow[mustRel(t, f, other)] == nil {
		t.Fatalf("slow = %+v after %d tries", st.Slow, tries)
	}
	f.st.lines, f.c.Budget = nil, 20*time.Second
	f.clean()
	f.same(codexThread, "", text, more)
}

// What waits to be sent takes several hooks. The one that comes first looks
// through all of it, and what it looked at is not read again by the next one.
func TestCodexABacklogIsLookedThroughBeforeItIsSent(t *testing.T) {
	for _, secret := range []bool{true, false} {
		t.Run(fmt.Sprintf("secret %v", secret), func(t *testing.T) {
			f, path, text := secretFixture(t)
			f.c.Budget = 300 * time.Millisecond
			f.st.put = slowPut(2 << 20)
			var asked []string
			f.c.Excluded = byName(func(dir string) bool { asked = append(asked, dir); return dir == "/secret" })
			more := codexLong("backlog", 400, 4096) + codexTurn("/a", "m")
			if secret {
				more += codexTurn("/secret", "m")
			}
			appendTo(t, path, more)
			f.relay(path)
			if secret {
				f.relay(path)
				f.same(codexThread, "", text)
				return
			}
			sent := func() int { return strings.Count(f.st.originals(t, codexThread, ""), "backlog") }
			for i := 0; i < 20 && sent() == 0; i++ { // a busy machine
				f.relay(path)
			}
			if n := sent(); n == 0 || n == 400 {
				t.Fatalf("%d lines are sent, want a part", n)
			}
			f.c.Budget = 100 * time.Millisecond
			asked = nil
			f.relay(path)
			if slices.Contains(asked, "/a") {
				t.Errorf("the folders asked about = %q: the backlog is read again", asked)
			}
			f.c.Budget, f.st.put = 20*time.Second, nil
			f.clean(path)
			f.same(codexThread, "", text, more)
		})
	}
}

// What cannot be looked at may be of the session and in an excluded folder.
func TestCodexNothingIsSentWhileAFileCannotBeChecked(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	f, path, text := secretFixture(t)
	more := codexLines("later", 1)
	appendTo(t, path, more)
	child := f.write(codexName("10-00-05", codexChild), rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/w", 1))
	if err := os.Chmod(child, 0); err != nil {
		t.Skip(err)
	}
	if rep := f.relay(path); len(rep.Notes) == 0 || !strings.Contains(rep.Notes[0], filepath.Base(child)) {
		t.Errorf("notes = %q, want one that names the file that cannot be read", rep.Notes)
	}
	f.clean(path) // noted once
	f.same(codexThread, "", text)
	if err := os.Chmod(child, 0o600); err != nil {
		t.Fatal(err)
	}
	f.forgetTries(codexThread)
	f.clean(path)
	f.same(codexThread, "", text, more)

	// The files of a folder that cannot be listed are not known. Those of a
	// folder that did not change since the session began are older than it.
	dir := filepath.Join(f.root, "2026", "12", "24")
	mkdir(t, dir)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	appendTo(t, path, more)
	if rep := f.relay(path); len(rep.Notes) == 0 || !strings.Contains(rep.Notes[0], filepath.Join("12", "24")) {
		t.Errorf("notes = %q, want one that names the folder", rep.Notes)
	}
	f.same(codexThread, "", text, more)
	began, _ := time.Parse(time.RFC3339, created)
	f.aged(dir, time.Since(began)+time.Hour)
	f.forgetTries(codexThread)
	f.clean(path)
	f.same(codexThread, "", text, more, more)
	text += more

	// A first line that is being written says nothing yet.
	other := f.write(codexName("10-00-06", codexOther), `{"type":"session_meta",`)
	appendTo(t, path, more)
	f.clean(path)
	f.same(codexThread, "", text, more)
	f.aged(other, 2*time.Minute) // it is left like that
	f.clean(path)
	f.same(codexThread, "", text, more, more)
}

// A file that was looked through and did not change is not opened again, also
// not by a later process. One that cannot be read any more shows it.
func TestCodexCheckedFilesAreNotReadAgain(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	f, path, text := secretFixture(t)
	child := f.write(codexName("10-00-05", codexChild), rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/w", 1))
	other := f.write(codexName("10-00-06", codexOther), rollout(codexOther, codexOther, created, "/elsewhere", 1))
	f.aged(child, time.Hour) // the sweep passes them
	f.aged(other, time.Hour)
	f.clean(path, child, other)
	appendTo(t, path, codexLines("one", 1))
	f.clean(path)
	for _, p := range []string{child, other} {
		if err := os.Chmod(p, 0); err != nil {
			t.Skip(err)
		}
	}
	appendTo(t, path, codexLines("two", 1))
	f.clean(path)
	f.same(codexThread, "", text, codexLines("one", 1), codexLines("two", 1))
	if raw := f.states()["codex-"+shortHash(codexThread)+"-looked.json"]; raw == "" || strings.Contains(raw, "/elsewhere") {
		t.Errorf("the state names the folder of another session: %s", raw)
	}
}

// states is the content of the state files, by name.
func (f *codexFixture) states() map[string]string {
	f.t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(f.stateDir)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(f.stateDir, e.Name()))
		if err != nil {
			f.t.Fatal(err)
		}
		out[e.Name()] = string(raw)
	}
	return out
}

func TestCodexStateFiles(t *testing.T) {
	f := newCodexFixture(t)
	text := rollout(codexThread, codexThread, created, "/w", 3)
	path := f.write(codexName("10-00-00", codexThread), text)
	f.clean(path)
	names := f.states()
	if len(names) < 3 {
		t.Errorf("states = %v", names)
	}
	for name, raw := range names {
		info, err := os.Stat(filepath.Join(f.stateDir, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, %v", name, info.Mode(), err)
		}
		if strings.Contains(raw, "input_text") || strings.Contains(raw, codexThread+" 1") {
			t.Errorf("%s holds what a line says: %s", name, raw)
		}
	}
	if info, err := os.Stat(f.stateDir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the folder has mode %v, %v", info.Mode(), err)
	}

	// Whatever is in the files, the next run goes on with the same lines.
	for name, damage := range map[string]func(string) string{
		"cut off":           func(raw string) string { return raw[:len(raw)/2] },
		"empty":             func(string) string { return "" },
		"another kind":      func(string) string { return `[1,"a"]` },
		"another version":   func(raw string) string { return strings.Replace(raw, `"version":1`, `"version":0`, 1) },
		"negative numbers":  func(raw string) string { return strings.Replace(raw, `"offset":`, `"offset":-`, 1) },
		"an offset too far": func(raw string) string { return strings.Replace(raw, `"offset":`, `"offset":9`, 1) },
		"no hash":           func(raw string) string { return strings.Replace(raw, `"last_hash"`, `"x"`, 1) },
		"a file that is no object": func(raw string) string {
			i := strings.Index(raw, `"files":{`)
			if i < 0 {
				return raw
			}
			return raw[:i] + `"files":{"a":null}}`
		},
		"far in the future": func(raw string) string { return strings.Replace(raw, `"since":"2`, `"since":"9`, 1) },
		"gone":              nil,
	} {
		t.Run(name, func(t *testing.T) {
			for file, raw := range f.states() {
				p := filepath.Join(f.stateDir, file)
				if damage == nil {
					os.Remove(p)
				} else if strings.HasSuffix(file, ".json") {
					write(t, p, damage(raw))
				}
			}
			more := codexLines(name, 2)
			text += more
			appendTo(t, path, more)
			f.t = t
			f.relay(path)
			f.forgetTries(codexThread) // a wrong offset can stop the file at first
			f.clean(path)
			f.same(codexThread, "", text)
		})
	}
}

// The states do not grow without end, and those of old sessions go.
func TestCodexStateIsBounded(t *testing.T) {
	f := newCodexFixture(t)
	mkdir(t, f.stateDir)
	r := &codexRun{Codex: f.c, rules: shortHash("")}
	st := f.loadSession(r, codexThread)
	now := time.Now()
	for i := range maxCodexFiles + 50 {
		rel := fmt.Sprintf("2026/12/23/%04d.jsonl", i)
		st.Files[rel] = &codexFile{Rollout: *codex.NewRollout(rel), ModTime: now.Add(time.Duration(i) * time.Second)}
	}
	long := &codexFile{Rollout: *codex.NewRollout("long"), ModTime: now.Add(24 * time.Hour)}
	long.Meta.Cwd = strings.Repeat("d", maxCodexEntry)
	st.Files["long"] = long
	r.saveSession(codexThread, st)
	got := f.loadSession(r, codexThread).Files
	if len(got) != maxCodexFiles || got["long"] != nil || got["2026/12/23/0549.jsonl"] == nil || got["2026/12/23/0010.jsonl"] != nil {
		t.Errorf("%d files are kept, want the newest %d", len(got), maxCodexFiles)
	}
	for i := range 3 * maxCodexNoted {
		f.relay(filepath.Join(t.TempDir(), fmt.Sprint(i)))
	}
	if folder, _ := r.loadFolder(); len(folder.Noted) != maxCodexNoted {
		t.Errorf("%d noted paths are kept", len(folder.Noted))
	}

	ago := func(name string, d time.Duration) string {
		p := filepath.Join(f.stateDir, name)
		write(t, p, "{}")
		f.aged(p, d)
		return p
	}
	gone := []string{ago("codex-0123456789abcdef.json", 31*24*time.Hour), ago("codex-0123456789abcdef.json.1.tmp", 2*time.Hour)}
	kept := []string{ago("codex-1123456789abcdef.json", 29*24*time.Hour), ago("sess-1.json", 99*24*time.Hour), ago("codex-00.lock", 99*24*time.Hour), ago("codex.json.2.tmp", time.Minute)}
	r.updateFolder(func(st *codexState) { st.Pruned = time.Now().Add(-25 * time.Hour) })
	f.relay()
	for _, p := range gone {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still there: %v", p, err)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
}

// Only regular files of the root are read, whatever a hook event names.
func TestCodexPathsOutsideTheRootAreNotRead(t *testing.T) {
	f := newCodexFixture(t)
	text := rollout(codexThread, codexThread, created, "/w", 1)
	outside := filepath.Join(t.TempDir(), codexName("10-00-00", codexThread))
	write(t, outside, text)
	link := filepath.Join(f.root, codexName("10-00-01", codexThread))
	if err := os.Symlink(outside, link); err != nil {
		t.Skip(err)
	}
	dir := filepath.Join(f.root, codexName("10-00-02", codexThread))
	mkdir(t, dir)
	for _, path := range []string{
		outside, link, filepath.Join(f.root, "..", filepath.Base(outside)), "sessions/" + filepath.Base(outside),
		f.write("notes.jsonl", text), f.root, dir,
	} {
		rep := f.relay(path)
		if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "not a rollout file in the Codex sessions folder") {
			t.Errorf("%s: notes = %q, want one", path, rep.Notes)
		}
		f.clean(path) // noted once
	}
	f.clean(filepath.Join(f.root, codexName("10-00-03", codexThread))) // it may come later
	if f.st.calls["put"] != 0 {
		t.Error("something was sent")
	}
}

func TestCodexStoppedFilesAreNotedOnce(t *testing.T) {
	f := newCodexFixture(t)
	path := f.write(codexName("10-00-00", codexThread), `{"type":"other"}`+"\n")
	rep := f.relay(path)
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], codex.NotARollout) {
		t.Fatalf("notes = %q", rep.Notes)
	}
	f.clean(path)
	f.forgetTries(codexThread)
	f.clean(path)

	// A file that was written anew keeps what is stored of it.
	good := f.write(codexName("10-00-00", codexOther), rollout(codexOther, codexOther, created, "/w", 2))
	f.clean(good)
	write(t, good, rollout(codexOther, codexOther, "2026-12-23T12:00:00Z", "/w", 3))
	if rep := f.relay(good); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], codex.Rewritten) {
		t.Errorf("notes = %q", rep.Notes)
	}
	f.same(codexOther, "", rollout(codexOther, codexOther, created, "/w", 2))

	// Once it can be stored, it is.
	text := rollout(codexThread, codexThread, created, "/w", 1)
	write(t, path, text)
	f.forgetTries(codexThread)
	f.clean(path)
	f.same(codexThread, "", text)
}

// forgetful is a server that loses the list of a session's files while drops
// is set.
type forgetful struct {
	*codexServer
	drops bool
}

func (s *forgetful) UpsertSession(ctx context.Context, in session.Session) error {
	if s.drops {
		in.RolloutFiles = nil
	}
	return s.codexServer.UpsertSession(ctx, in)
}

// A reason that can pass is no end: the file is tried again now and then, also
// when its session has ended and only the events of others come.
func TestCodexAStoppedFileIsTriedAgainOnceItsReasonPassed(t *testing.T) {
	last := codexLines("the last words", 2)
	one := rollout(codexThread, codexThread, created, "/w", 1)
	hide := func(t *testing.T, path string) func() {
		if err := os.Chmod(path, 0); err != nil || os.Getuid() == 0 {
			t.Skip("every file can be read", err)
		}
		return func() {
			if err := os.Chmod(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	for reason, c := range map[string]struct {
		breaks func(t *testing.T, f *codexFixture) (repair func())
		want   string
	}{
		codex.Unreadable: {func(t *testing.T, f *codexFixture) func() {
			path := f.write(codexName("10-00-00", codexThread), one)
			f.clean(path)
			appendTo(t, path, last)
			return hide(t, path)
		}, one + last},
		codex.PreviousFile: {func(t *testing.T, f *codexFixture) func() {
			path := f.write(codexName("10-00-00", codexThread), `{"type":"other"}`+"\n")
			f.write(codexName("11-00-00", codexThread+"_"+codexChild), rollout(codexThread, codexThread, "2026-12-23T11:00:00Z", "/w", 0)+last)
			return func() { write(t, path, one) }
		}, one + rollout(codexThread, codexThread, "2026-12-23T11:00:00Z", "/w", 0) + last},
		codex.NotTaken: {func(t *testing.T, f *codexFixture) func() {
			f.write(codexName("10-00-00", codexThread), one+last)
			st := &forgetful{f.st, true}
			f.c.Store = st
			return func() { st.drops = false }
		}, one + last},
	} {
		t.Run(reason, func(t *testing.T) {
			f := newCodexFixture(t)
			repair := c.breaks(t, f)
			all, err := f.c.Root.ListAll()
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range all.Files {
				f.aged(filepath.Join(f.root, file.Rel), time.Hour)
			}
			r := &codexRun{Codex: f.c}
			r.updateFolder(func(st *codexState) { st.Since = time.Now().Add(-2 * time.Hour) })
			if rep := f.relay(); !strings.Contains(strings.Join(rep.Notes, "\n"), reason) {
				t.Fatalf("notes = %q, want the reason", rep.Notes)
			}
			f.clean() // noted once
			repair()
			f.clean()
			f.forgetTries(codexThread)
			f.clean()
			f.same(codexThread, "", c.want)
			f.clean()
			if st, _ := r.loadFolder(); time.Since(st.Since) > time.Minute {
				t.Errorf("since = %v: it stays behind", st.Since)
			}
		})
	}

	t.Run("a folder", func(t *testing.T) {
		f := newCodexFixture(t)
		path := f.write(codexName("10-00-00", codexThread), one)
		f.clean(path)
		appendTo(t, path, last)
		f.aged(path, time.Hour)
		(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) { st.Since = time.Now().Add(-2 * time.Hour) })
		repair := hide(t, filepath.Dir(path))
		if rep := f.relay(); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], filepath.Join("12", "23")) {
			t.Errorf("notes = %q, want one that names the folder", rep.Notes)
		}
		f.clean() // noted once
		repair()
		f.clean()
		f.same(codexThread, "", one, last)
	})

	t.Run("not for ever", func(t *testing.T) {
		f := newCodexFixture(t)
		path := f.write(codexName("10-00-00", codexThread), one)
		f.clean()
		defer hide(t, path)()
		f.aged(path, codexKeep+time.Hour)
		r := &codexRun{Codex: f.c}
		r.updateFolder(func(st *codexState) { st.Since = time.Now().Add(-codexKeep - 2*time.Hour) })
		f.relay()
		if st, _ := r.loadFolder(); time.Since(st.Since) > time.Minute {
			t.Errorf("since = %v: a file as old as that holds it", st.Since)
		}
	})
}

// One file that the server does not take does not hold the others.
func TestCodexAFailureHoldsOnlyItsFile(t *testing.T) {
	f := newCodexFixture(t)
	bad, good := rollout(codexThread, codexThread, created, "/w", 1), rollout(codexOther, codexOther, created, "/w", 1)
	f.aged(f.write(codexName("10-00-00", codexThread), bad), time.Hour)
	f.write(codexName("10-00-01", codexOther), good)
	f.st.put = func(context.Context, int) error {
		if f.st.seqs != nil && len(f.st.originals(t, codexOther, "")) == 0 && f.st.calls["put"] == 1 {
			return errors.New("the server says no")
		}
		return nil
	}
	if rep := f.relay(); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "the server says no") {
		t.Errorf("notes = %q", rep.Notes)
	}
	f.same(codexOther, "", good)
	st, _ := (&codexRun{Codex: f.c}).loadFolder()
	if time.Since(st.Since) < 50*time.Minute {
		t.Errorf("the failed file is left behind: since = %v", st.Since)
	}
	f.forgetTries(codexThread)
	f.clean()
	f.same(codexThread, "", bad)
}

// The state says for each sessions folder up to when its files are sent, and
// nothing for one that is not there.
func TestCodexEachSessionsFolderHasItsOwnState(t *testing.T) {
	for name, between := range map[string]func(t *testing.T, f *codexFixture){
		"another folder": func(t *testing.T, f *codexFixture) {
			a := f.c.Root
			f.c.Root = codex.Root(t.TempDir())
			f.clean()
			f.long(time.Second)
			f.c.Root = a
		},
		"the folder is away": func(t *testing.T, f *codexFixture) {
			if err := os.Rename(f.root, f.root+".away"); err != nil {
				t.Fatal(err)
			}
			f.clean()
			f.long(time.Second)
			if err := os.Rename(f.root+".away", f.root); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCodexFixture(t)
			text, more := rollout(codexThread, codexThread, created, "/w", 1), codexLines("the last words", 1)
			path := f.write(codexName("10-00-00", codexThread), text)
			f.aged(path, time.Hour)
			f.clean()
			appendTo(t, path, more)
			f.aged(path, time.Minute)
			(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) { st.Since = time.Now().Add(-10 * time.Minute) })
			between(t, f)
			f.clean()
			f.same(codexThread, "", text, more)
		})
		t.Run(name+", a slow file", func(t *testing.T) {
			f, _, text, more := blocked(t)
			between(t, f)
			f.long(20 * time.Second)
			f.clean()
			f.same(codexThread, "", text, more)
		})
	}
}

// A way to the server that ends large requests, with whatever error, gets
// smaller ones.
func TestCodexABatchThatFailsBecomesSmaller(t *testing.T) {
	f := newCodexFixture(t)
	text := rollout(codexThread, codexThread, created, "/w", 1) + codexLong("one", 400, 4096)
	path := f.write(codexName("10-00-00", codexThread), text)
	f.st.put = func(_ context.Context, bytes int) error {
		if bytes > 200<<10 {
			return errors.New("504 Gateway Timeout")
		}
		return nil
	}
	for range 20 {
		f.relay(path)
	}
	f.same(codexThread, "", text)
}

// A server that hangs says little of a small file. The next hook tries again, and
// only a file that is cut off each time gets a long try.
func TestCodexASmallBatchThatIsCutOff(t *testing.T) {
	hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	for name, hangs := range map[string]func(st *codexServer, on bool){
		"the lines": func(st *codexServer, on bool) {
			if st.put = nil; on {
				st.put = func(ctx context.Context, _ int) error { return hang(ctx) }
			}
		},
		"the session": func(st *codexServer, on bool) {
			if st.session = nil; on {
				st.session = hang
			}
		},
	} {
		for _, cuts := range []int{codexCuts - 1, codexCuts} {
			t.Run(fmt.Sprintf("%s, %d times", name, cuts), func(t *testing.T) {
				f := newCodexFixture(t)
				text := rollout(codexThread, codexThread, created, "/w", 1)
				path := f.write(codexName("10-00-00", codexThread), text)
				hangs(f.st, true)
				for i := range cuts {
					ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
					if i == 0 {
						ctx, cancel = context.WithTimeout(context.Background(), codexSlow+200*time.Millisecond)
					}
					c := f.c
					c.Paths = []string{path}
					rep := c.Run(ctx)
					cancel()
					if want := map[bool]int{true: 1}[i == 0]; len(rep.Notes) != want {
						t.Errorf("notes = %q, want %d", rep.Notes, want)
					}
				}
				if slow := f.folder().Slow; (len(slow) == 1) != (cuts == codexCuts) {
					t.Errorf("slow = %v", slow)
				}
				hangs(f.st, false)
				if cuts == codexCuts {
					f.long(20 * time.Second)
				}
				f.clean(path)
				f.same(codexThread, "", text)
				if slow := f.folder().Slow; len(slow) != 0 {
					t.Errorf("slow = %v", slow)
				}
			})
		}
	}
}

// The files that changed can be so many that a run cannot look at the first line
// of each. Each run then gets further, also when since cannot move.
func TestCodexASweepGoesOnWhereTheLastOneEnded(t *testing.T) {
	f := newCodexFixture(t)
	f.backlog(100, 0, 2*time.Hour)
	bad := f.write(codexName("09-00-00", codexOther), rollout(codexOther, codexOther, created, "/w", 1))
	f.aged(bad, 3*time.Hour)
	refuse := errors.New("the server says no")
	f.st.lines = func(_ context.Context, lines []session.TranscriptLine) error {
		if lines[0].SessionID == codexOther {
			return refuse
		}
		return nil
	}
	(&codexRun{Codex: f.c, now: time.Now}).updateFolder(func(st *codexState) { st.Since = time.Now().Add(-4 * time.Hour) })
	const last = "01a2b000-0000-7000-8000-000000000009"
	text := rollout(last, last, created, "/w", 1)
	f.write(codexName("11-00-00", last), text)
	for range 20 {
		r := f.c.run()
		at := time.Now()
		r.now = func() time.Time { at = at.Add(f.c.Budget / 30); return at } // 30 looks at the time make a run
		r.sweep(context.Background())
	}
	f.same(last, "", text)
}

// Only an error of the file system is one of the file.
func TestCodexARefusedConnectionIsNoUnreadableFile(t *testing.T) {
	f := newCodexFixture(t)
	text := rollout(codexThread, codexThread, created, "/w", 1)
	path := f.write(codexName("10-00-00", codexThread), text)
	f.st.put = func(context.Context, int) error {
		return fmt.Errorf("remote: %w", &url.Error{Op: "Put", URL: "https://clued.test", Err: &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EPERM)}})
	}
	if rep := f.relay(path); len(rep.Notes) != 1 || strings.Contains(rep.Notes[0], codex.Unreadable) {
		t.Errorf("notes = %q", rep.Notes)
	}
	f.st.put = nil
	f.clean(path)
	f.same(codexThread, "", text)
}

func TestCodexUnreadableFoldersAreOneNote(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every folder")
	}
	f := newCodexFixture(t)
	for i := range maxCodexNoted + 8 {
		dir := filepath.Join(f.root, "2026", "11", fmt.Sprint(i))
		mkdir(t, dir)
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
	}
	if rep := f.relay(); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], fmt.Sprint(maxCodexNoted+8)) {
		t.Errorf("notes = %q, want one with the count", rep.Notes)
	}
	f.clean()
}

// A time in the future is one of a clock that was ahead.
func TestCodexATryInTheFutureDoesNotCount(t *testing.T) {
	ahead := time.Now().Add(24 * time.Hour)
	f, _, text, more := blocked(t)
	(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) {
		for _, l := range st.Slow {
			l.Tried = ahead
		}
	})
	f.long(20 * time.Second)
	f.clean()
	f.same(codexThread, "", text, more)

	f = newCodexFixture(t)
	path := f.write(codexName("10-00-00", codexThread), `{"type":"other"}`+"\n")
	f.relay(path)
	r := f.c.run()
	st := f.loadSession(r, codexThread)
	for _, file := range st.Files {
		file.Tried = ahead
	}
	r.saveSession(codexThread, st)
	write(t, path, text)
	f.clean(path)
	f.same(codexThread, "", text)
}

// tooSlow makes a write that has the text, or any when it is empty, take the
// time given.
func (f *codexFixture) tooSlow(text string, takes time.Duration) {
	f.st.lines = func(ctx context.Context, lines []session.TranscriptLine) error {
		if !slices.ContainsFunc(lines, func(l session.TranscriptLine) bool { return strings.Contains(l.Original, text) }) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(takes):
			return nil
		}
	}
}

// long is a long try, as a new process.
func (f *codexFixture) long(budget time.Duration) CodexReport {
	c := f.c
	c.Budget = budget
	return c.RunLong(context.Background())
}

func (f *codexFixture) folder() codexState {
	st, _ := (&codexRun{Codex: f.c}).loadFolder()
	return st
}

// blocked is a session whose next line needs a second, which is more than a
// hook has, with another line after it.
func blocked(t *testing.T) (f *codexFixture, path, text, more string) {
	f = newCodexFixture(t)
	text = rollout(codexThread, codexThread, created, "/w", 1)
	path = f.write(codexName("10-00-00", codexThread), text)
	f.clean(path)
	f.tooSlow("HUGE", time.Second)
	more = codexLong("HUGE", 1, codexMinChunk) + codexLines("after it", 1)
	appendTo(t, path, more)
	f.c.Budget = 200 * time.Millisecond
	for i := 0; i < 20 && len(f.folder().Slow) == 0; i++ {
		f.relay(path)
	}
	if len(f.folder().Slow) != 1 {
		t.Fatal("the line is cut off at every hook")
	}
	f.same(codexThread, "", text)
	return f, path, text, more
}

// A line that a hook has no time for is not passed and does not hold the file
// for ever: it gets a try of its own.
func TestCodexALineThatNeedsLongerGetsALongTry(t *testing.T) {
	f, path, text, more := blocked(t)
	f.st.seqs = nil
	f.clean(path) // it is left to the long try
	if len(f.st.seqs) != 0 {
		t.Errorf("the hook sent the lines %v", f.st.seqs)
	}
	f.aged(path, time.Hour) // the session has ended
	f.clean()
	if rep := f.long(20 * time.Second); len(rep.Notes) != 0 || rep.Lines == 0 {
		t.Errorf("report = %+v", rep)
	}
	f.clean()
	f.same(codexThread, "", text, more)
	if st := f.folder(); len(st.Slow) != 0 {
		t.Errorf("state = %+v", st)
	}
	if _, err := os.Stat((&codexRun{Codex: f.c}).longPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the state still names the long try: %v", err)
	}
	if rep := f.long(time.Second); !reflect.DeepEqual(rep, CodexReport{}) {
		t.Errorf("a long try without a line for it: %+v", rep)
	}
}

// A long try goes on for a few seconds after the line. The hooks send what is
// left then, also of a file that did not change for long.
func TestCodexWhatALongTryLeavesIsForTheHooks(t *testing.T) {
	f, path, text, more := blocked(t)
	rest := codexLong("rest", 8, codexMinChunk)
	appendTo(t, path, rest)
	f.aged(path, time.Hour)
	(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) {
		st.Slow[mustRel(t, f, path)].ModTime = time.Now().Add(-2 * time.Hour) // a file only gets newer
	})
	f.clean()
	if since := f.folder().Since; time.Since(since) > time.Minute {
		t.Fatalf("since = %v waits for the slow file", since)
	}
	f.tooSlow("", 700*time.Millisecond) // each line
	f.long(20 * time.Second)
	if n, _ := f.st.CountTranscriptLines(context.Background(), account, codexThread); n < 4 || n > 11 {
		t.Fatalf("%d lines are stored after the long try, want some of the rest", n)
	}
	f.st.lines, f.c.Budget = nil, 20*time.Second
	f.clean()
	f.same(codexThread, "", text, more, rest)
}

// When the long try fails too, that is noted once, with the file and the line,
// and the next one comes after ten minutes.
func TestCodexALongTryThatFails(t *testing.T) {
	f, path, text, more := blocked(t)
	rep := f.long(300 * time.Millisecond)
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "line 3 of") || !strings.Contains(rep.Notes[0], filepath.Base(path)) || strings.Contains(rep.Notes[0], "HUGE") {
		t.Errorf("notes = %q, want one that names the file and the line", rep.Notes)
	}
	later := func() {
		(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) {
			for _, l := range st.Slow {
				l.Tried = l.Tried.Add(-codexLongEvery)
			}
		})
	}
	f.st.seqs = nil
	f.clean(path)
	if rep := f.long(20 * time.Second); !reflect.DeepEqual(rep, CodexReport{}) || len(f.st.seqs) != 0 {
		t.Errorf("it is tried again at once: %+v, %v", rep, f.st.seqs)
	}
	later()
	if rep := f.long(300 * time.Millisecond); len(rep.Notes) != 0 || len(f.st.seqs) == 0 {
		t.Errorf("the second long try: %+v, sent %v, want nothing noted", rep, f.st.seqs)
	}
	f.tooSlow("HUGE", 0)
	later()
	f.long(20 * time.Second)
	f.clean(path)
	f.same(codexThread, "", text, more)
}

// The first look at a file reads all of it. It ends with the time of the hook as
// well, and one that would never have enough gets a long try.
func TestCodexAFileThatIsTooLongToFindItsPlace(t *testing.T) {
	f := newCodexFixture(t)
	f.c.ExcludePaths = []string{"/secret"}
	f.c.Excluded = byName(func(dir string) bool { time.Sleep(10 * time.Millisecond); return dir == "/secret" })
	text := rollout(codexThread, codexThread, created, "/w", 1) + strings.Repeat(codexTurn("/w", "m"), 100) + codexLong("long", 1, codexMinChunk)
	path := f.write(codexName("10-00-00", codexThread), text)
	hook := func() CodexReport {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		c, from := f.c, time.Now()
		c.Paths = []string{path}
		rep := c.Run(ctx)
		if took := time.Since(from); took > 700*time.Millisecond {
			t.Errorf("a hook with 200ms took %v", took)
		}
		return rep
	}
	for range codexCuts + 1 {
		hook()
	}
	f.same(codexThread, "", "")
	if rep := f.long(300 * time.Millisecond); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], filepath.Base(path)+" could not be read through") {
		t.Errorf("notes = %q, want one that names the file", rep.Notes)
	}
	(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) { st.Slow[mustRel(t, f, path)].Tried = time.Time{} })
	if rep := f.long(20 * time.Second); len(rep.Notes) != 0 {
		t.Errorf("notes = %q", rep.Notes)
	}
	f.clean(path)
	f.same(codexThread, "", text)
}

func mustRel(t *testing.T, f *codexFixture, path string) string {
	t.Helper()
	rel, err := f.c.Root.Rel(path)
	if err != nil {
		t.Fatal(err)
	}
	return rel
}

// While a long try has the session, no hook waits for it, and those of other
// sessions send as always.
func TestCodexNoHookWaitsForALongTry(t *testing.T) {
	f, path, text, more := blocked(t)
	const second = "01a2b000-0000-7000-8000-000000000009"
	due := rollout(second, second, created, "/w", 1)
	rel := mustRel(t, f, f.write(codexName("10-00-02", second), due))
	(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) {
		for _, l := range st.Slow {
			l.Tried = time.Now().Add(-2 * codexLongEvery) // its turn is first
		}
		st.Slow[rel] = &codexSlowFile{ModTime: time.Now(), Tried: time.Now().Add(-codexLongEvery)}
	})
	begun := make(chan bool)
	once := sync.OnceFunc(func() { close(begun) })
	f.tooSlow("HUGE", 3*time.Second)
	slow := f.st.lines
	f.st.lines = func(ctx context.Context, lines []session.TranscriptLine) error {
		if strings.Contains(lines[0].Original, "HUGE") {
			once()
		}
		return slow(ctx, lines)
	}
	done := make(chan CodexReport)
	go func() { done <- f.long(20 * time.Second) }()
	<-begun
	f.c.Budget = 20 * time.Second
	sub := rollout(codexChild, codexThread, "2026-12-23T10:00:05Z", "/w", 1)
	child := f.write(codexName("10-00-05", codexChild), sub)
	other := rollout(codexOther, codexOther, created, "/w", 1)
	from := time.Now()
	f.clean(path, child, f.write(codexName("10-00-01", codexOther), other))
	f.long(20 * time.Second) // nor for the turn of another long try
	if took := time.Since(from); took > 2*time.Second {
		t.Errorf("a hook waited %v", took)
	}
	f.same(codexOther, "", other)
	f.same(codexThread, "", text)
	f.same(second, "", "")
	<-done
	f.long(20 * time.Second)
	f.same(second, "", due)
	f.clean(path, child)
	f.same(codexThread, "", text, more)
	f.same(codexThread, codexChild, sub)
}

// The lines are sent, but the time is over, or the server fails, before the
// model that they name is set. The next hook sets it, of whatever session, also
// when the file does not change any more.
func TestCodexTheModelOfTheLastLinesIsNotLost(t *testing.T) {
	turnAt := func(at, model string) string {
		return strings.Replace(codexTurn("/w", model), "2026-12-23T10:00:00Z", at, 1)
	}
	for name, fails := range map[string]func(ctx context.Context) error{
		"cut off": func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
		"refused": func(context.Context) error { return errors.New("the server says no") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newCodexFixture(t)
			text := rollout(codexThread, codexThread, created, "/w", 1)
			path := f.write(codexName("10-00-00", codexThread), text)
			f.clean(path)
			appendTo(t, path, turnAt("2026-12-23T10:00:05Z", "gpt-a")+turnAt("2026-12-23T10:00:06Z", "gpt-b"))
			f.aged(path, time.Hour)
			(&codexRun{Codex: f.c}).updateFolder(func(st *codexState) { st.Since = time.Now().Add(-2 * time.Hour) })
			f.st.model = fails
			f.c.Budget = 300 * time.Millisecond
			f.relay(path)
			f.same(codexThread, "", text, turnAt("2026-12-23T10:00:05Z", "gpt-a"), turnAt("2026-12-23T10:00:06Z", "gpt-b"))
			f.relay()
			f.st.model, f.st.seqs, f.c.Budget = nil, nil, 20*time.Second
			f.forgetTries(codexThread)
			f.clean()
			f.clean(path)
			d, err := f.st.GetSession(context.Background(), account, codexThread)
			if at, _ := d["model_changed_at"].(time.Time); err != nil || d["model"] != "gpt-b" || at.Format(time.RFC3339) != "2026-12-23T10:00:06Z" {
				t.Errorf("model = %v since %v, %v; want gpt-b since its line", d["model"], d["model_changed_at"], err)
			}
			if len(f.st.seqs) != 0 {
				t.Errorf("the lines %v are sent again", f.st.seqs)
			}
		})
	}
	t.Run("a newer one is known", func(t *testing.T) {
		f := newCodexFixture(t)
		path := f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/w", 1)+codexTurn("/w", "gpt-a"))
		f.st.model = func(context.Context) error { return errors.New("the server says no") }
		f.relay(path)
		f.st.model = nil
		if _, _, err := f.st.SetModel(context.Background(), account, codexThread, "gpt-c", time.Now()); err != nil {
			t.Fatal(err)
		}
		f.forgetTries(codexThread)
		f.clean(path)
		if d, err := f.st.GetSession(context.Background(), account, codexThread); err != nil || d["model"] != "gpt-c" {
			t.Errorf("model = %v, %v", d["model"], err)
		}
	})
}

func TestCodexLimitsSample(t *testing.T) {
	f := newCodexFixture(t)
	now := time.Now()
	path := f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/w", 1)+
		codexTurn("/w", "gpt-a")+tokenCount(now.Add(-time.Minute), 100)+tokenCount(now, 200)+codexLines("x", 1))
	f.clean(path)
	if len(f.samples) != 1 || f.samples[0].SessionID != codexThread || f.samples[0].Cwd != "/w" || f.samples[0].Model["id"] != "gpt-a" || f.samples[0].ContextWindow["used_percentage"] != 20.0 {
		t.Fatalf("samples = %+v, want one of the newest token_count", f.samples)
	}
	appendTo(t, path, codexLines("y", 1))
	f.clean(path)
	appendTo(t, path, tokenCount(now.Add(-limits.Heartbeat-time.Minute), 300))
	f.clean(path)
	f.clean(f.write(codexName("10-00-05", codexChild), rollout(codexChild, codexThread, created, "/w", 1)+tokenCount(now, 400)))
	if len(f.samples) != 1 {
		t.Errorf("samples = %+v, want none of an old line, of no line and of a subagent", f.samples[1:])
	}
}

// Each line of a file, and what it says of its session, goes the way of the folder that
// the turn was in, and the session's record that of the folder that the file began in,
// whichever repository the hook is in.
func TestARolloutFileGoesThroughTheStoreOfItsFolder(t *testing.T) {
	files := func(f *codexFixture) (named string) {
		named = f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/one", 1)+codexTurn("/two", "gpt-one"))
		f.write(codexName("10-00-05", codexChild), rollout(codexChild, codexThread, created, "/two", 1))
		f.write(codexName("10-00-00", codexOther), rollout(codexOther, codexOther, created, "/two", 1)+codexTurn("/two", "gpt-two")+tokenCount(time.Now(), 100))
		return named
	}
	t.Run("each file has the store of its folder", func(t *testing.T) {
		f := newCodexFixture(t)
		written := f.storesFor(nil)
		f.clean(files(f))
		want := []string{
			"/one lines of " + codexThread, "/one record of " + codexThread,
			"/two lines of " + codexThread, "/two lines of " + codexChild, "/two lines of " + codexOther, "/two model gpt-one", "/two model gpt-two", "/two record of " + codexThread, "/two record of " + codexOther, "/two sample of " + codexOther,
		}
		slices.Sort(want)
		if got := written(); !slices.Equal(got, want) {
			t.Errorf("written = %q, want %q", got, want)
		}
	})
	t.Run("the file before it has its own", func(t *testing.T) {
		f := newCodexFixture(t)
		written := f.storesFor(nil)
		first := f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/one", 1))
		f.aged(first, 2*codexFirst) // the sweep does not come to it
		f.clean(f.write(codexName("10-00-09", codexThread), rollout(codexThread, codexThread, "2026-12-23T10:00:09Z", "/two", 1)))
		want := []string{"/one lines of " + codexThread, "/one record of " + codexThread, "/two lines of " + codexThread, "/two record of " + codexThread}
		if got := written(); !slices.Equal(got, want) {
			t.Errorf("written = %q, want %q", got, want)
		}
	})
	t.Run("a model that an earlier run left", func(t *testing.T) {
		f := newCodexFixture(t)
		written := f.storesFor(nil)
		f.st.model = func(context.Context) error { return errors.New("away") }
		path := f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/one", 1)+codexTurn("/one", "gpt-one"))
		f.relay(path)
		f.st.model = nil
		f.forgetTries(codexThread)
		written()
		f.clean(path)
		if got := written(); !slices.Equal(got, []string{"/one model gpt-one"}) {
			t.Errorf("written = %q, want the model by the store of the folder", got)
		}
	})
	t.Run("without StoreFor", func(t *testing.T) {
		f := newCodexFixture(t)
		written := f.storesFor(nil)
		f.c.StoreFor = nil
		f.clean(files(f))
		got := written()
		if len(got) != 8 || slices.ContainsFunc(got, func(s string) bool { return !strings.HasPrefix(s, "own ") }) {
			t.Errorf("written = %q, want all of it by Store", got)
		}
	})
}

func TestARolloutFileWhoseStoreIsNotToldWaits(t *testing.T) {
	notTold := func() map[string]error { return map[string]error{"/two": errors.New("not told")} }
	t.Run("the others are sent", func(t *testing.T) {
		f := newCodexFixture(t)
		untold := notTold()
		written := f.storesFor(untold)
		one, two := rollout(codexThread, codexThread, created, "/one", 1), rollout(codexOther, codexOther, created, "/two", 1)
		path := f.write(codexName("10-00-00", codexThread), one)
		f.aged(f.write(codexName("10-00-00", codexOther), two), time.Hour)
		f.aged(f.write(codexName("10-00-05", codexChild), rollout(codexChild, codexChild, created, "/two", 1)), time.Hour)
		for range 3 {
			rep := f.relay(path)
			if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "not told") || strings.Contains(rep.Notes[0], "/two") {
				t.Errorf("notes = %q, want one for the run, without the folder", rep.Notes)
			}
		}
		if got := written(); !slices.Equal(got, []string{"/one lines of " + codexThread, "/one record of " + codexThread}) {
			t.Errorf("written = %q, want the file of /one", got)
		}
		if st := f.loadSession(f.c.run(), codexOther); len(st.Files) != 0 {
			t.Errorf("the state names the file that waits: %+v", st.Files)
		}
		delete(untold, "/two")
		f.clean(path)
		f.same(codexThread, "", one)
		f.same(codexOther, "", two)
	})
	t.Run("what is new in a file that was sent", func(t *testing.T) {
		f := newCodexFixture(t)
		untold := map[string]error{}
		f.storesFor(untold)
		text, more := rollout(codexThread, codexThread, created, "/two", 1), codexLines("more", 1)
		path := f.write(codexName("10-00-00", codexThread), text)
		f.clean(path)
		untold["/two"] = errors.New("not told")
		appendTo(t, path, more)
		f.relay(path)
		f.same(codexThread, "", text)
		delete(untold, "/two")
		f.clean() // an event of another session
		f.same(codexThread, "", text, more)
	})
	t.Run("from the turn in that folder on", func(t *testing.T) {
		f := newCodexFixture(t)
		untold := notTold()
		f.storesFor(untold)
		one := rollout(codexThread, codexThread, created, "/one", 1) + codexTurn("/one", "gpt-one") + codexLines("one", 2)
		two := codexTurn("/two", "gpt-two") + codexLines("two", 2) + codexTurn("/one", "gpt-one") + codexLines("again", 1)
		path := f.write(codexName("10-00-00", codexThread), one+two)
		for range 2 {
			if rep := f.relay(path); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "not told") || strings.Contains(rep.Notes[0], "/two") {
				t.Errorf("notes = %q, want one, without the folder", rep.Notes)
			}
			f.same(codexThread, "", one)
		}
		delete(untold, "/two")
		written := f.storesFor(untold)
		f.clean() // an event of another session
		f.same(codexThread, "", one, two)
		if got := written(); !slices.Contains(got, "/one lines of "+codexThread) || !slices.Contains(got, "/two lines of "+codexThread) || !slices.Contains(got, "/two model gpt-two") {
			t.Errorf("written = %q, want each turn by its folder", got)
		}
	})
	t.Run("the file before it", func(t *testing.T) {
		f := newCodexFixture(t)
		untold := notTold()
		written := f.storesFor(untold)
		first := rollout(codexThread, codexThread, created, "/two", 1)
		second := rollout(codexThread, codexThread, "2026-12-23T10:00:09Z", "/one", 1)
		f.write(codexName("10-00-00", codexThread), first)
		path := f.write(codexName("10-00-09", codexThread), second)
		if rep := f.relay(path); len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "not told") {
			t.Errorf("notes = %q, want one", rep.Notes)
		}
		if got := written(); len(got) != 0 {
			t.Errorf("written = %q, want nothing: the second file goes after the first", got)
		}
		delete(untold, "/two")
		f.clean(path)
		f.same(codexThread, "", first, second)
	})
	t.Run("a file that waits for a long try", func(t *testing.T) {
		f, path, text, more := blocked(t)
		untold := map[string]error{"/w": errors.New("not told")}
		f.storesFor(untold)
		if rep := f.long(20 * time.Second); len(rep.Notes) != 1 || rep.Lines != 0 {
			t.Errorf("report = %+v, want a note", rep)
		}
		if slow := f.folder().Slow; len(slow) != 1 {
			t.Errorf("slow = %+v, want the file", slow)
		}
		delete(untold, "/w") // the long try was not used up
		if rep := f.long(20 * time.Second); len(rep.Notes) != 0 || rep.Lines == 0 {
			t.Errorf("report = %+v", rep)
		}
		f.clean(path)
		f.same(codexThread, "", text, more)
	})
}

func TestCodexLinesTooLargeAreCounted(t *testing.T) {
	f := newCodexFixture(t)
	deep := `{"type":"event_msg","payload":` + strings.Repeat("[", 300) + strings.Repeat("]", 300) + "}\n"
	path := f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/w", 1)+deep+codexLines("after", 1))
	refusing := &refusesDeep{f.st}
	f.c.Store = refusing
	if rep := f.clean(path); rep.TooLarge != 1 {
		t.Errorf("report = %+v, want one line too large", rep)
	}
	if rep := f.clean(path); rep.TooLarge != 0 {
		t.Errorf("it is counted again: %+v", rep)
	}
	if n, _ := f.st.CountTranscriptLines(context.Background(), account, codexThread); n != 3 {
		t.Errorf("%d lines are stored, want the other 3", n)
	}
}

type refusesDeep struct{ *codexServer }

func (r *refusesDeep) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	var seqs []int
	lines = slices.DeleteFunc(slices.Clone(lines), func(l session.TranscriptLine) bool {
		deep := strings.Contains(l.Original, "[[[[")
		if deep {
			seqs = append(seqs, l.Seq)
		}
		return deep
	})
	if err := r.codexServer.UpsertTranscriptLines(ctx, lines); err != nil || seqs == nil {
		return err
	}
	return session.LinesTooLarge{Seqs: seqs}
}

// The state of the design: JSON whose keys other programs could read.
func TestCodexStateIsReadable(t *testing.T) {
	f := newCodexFixture(t)
	f.clean(f.write(codexName("10-00-00", codexThread), rollout(codexThread, codexThread, created, "/w", 1)))
	var st struct {
		Version int
		Files   map[string]struct {
			Offset   int64
			Lines    int
			FirstSeq int `json:"first_seq"`
			Done     bool
		}
	}
	if err := json.Unmarshal([]byte(f.states()["codex-"+shortHash(codexThread)+".json"]), &st); err != nil {
		t.Fatal(err)
	}
	if got := st.Files[filepath.Join("2026", "12", "23", codexName("10-00-00", codexThread))]; st.Version != 1 || got.Lines != 2 || got.Offset == 0 || !got.Done {
		t.Errorf("state = %+v", st)
	}
}

// Released versions take a marker by its version and rules alone.
func TestCodexAReleasedVersionTakesTheMarker(t *testing.T) {
	f, _, _ := secretFixture(t)
	for _, input := range []map[string]any{{"workdir": "/secret"}, {"environment_id": "other"}} {
		event := session.Doc{"session_id": codexThread, "clued_agent": "codex", "cwd": "/w", "tool_name": "Bash", "tool_input": input}
		if _, err := f.c.MayStore(context.Background(), event); !errors.Is(err, codex.ErrExcluded) {
			t.Fatalf("MayStore = %v", err)
		}
		var st struct {
			Version int    `json:"version"`
			Rules   string `json:"rules"`
		}
		r := f.c.run()
		if !readState(r.marker(codexThread).Path, &st) || st.Version != 1 || st.Rules != r.rules {
			t.Errorf("marker = %+v, want version 1 and the rules %s", st, r.rules)
		}
	}
}

// Only the events of Codex that wait say something of a session of Codex, and they
// say it to the events that clued writes itself too.
func TestCodexTheWaitingEvents(t *testing.T) {
	for _, c := range []struct {
		waits, agent string
		want         error
	}{
		{`{"session_id":"` + codexThread + `","clued_agent":"codex","cwd":"/secret"}`, "codex", codex.ErrExcluded},
		{`{"session_id":"` + codexThread + `","clued_agent":"codex","cwd":"/secret"}`, "", codex.ErrExcluded},
		{`{"session_id":"` + codexThread + `","clued_agent":"codex","clued_folder":"/secret"}`, "codex", codex.ErrExcluded},
		{`{"session_id":"` + codexThread + `","clued_agent":"codex","cwd":"/w"}`, "codex", nil},
		{`{"session_id":"` + codexOther + `","clued_agent":"codex","cwd":"/secret"}`, "codex", nil},
		{`{"session_id":"` + codexThread + `","clued_agent":"claude-code","cwd":"/secret"}`, "codex", nil},
		{`{"session_id":"` + codexThread + `","cwd":"/secret"`, "codex", nil},
	} {
		f, _, _ := secretFixture(t)
		f.c.Waiting = exclusion.NewCodexWaiting(func(visit func([]byte)) { visit([]byte(c.waits)) }, f.c.Excluded)
		event := session.Doc{"session_id": codexThread, "cwd": "/w"}
		if c.agent != "" {
			event["clued_agent"] = c.agent
		}
		if _, err := f.c.MayStore(context.Background(), event); !errors.Is(err, c.want) {
			t.Errorf("%s waits, an event of %q: %v, want %v", c.waits, c.agent, err, c.want)
		}
	}
}
