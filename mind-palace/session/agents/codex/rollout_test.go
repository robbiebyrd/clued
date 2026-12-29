package codex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const account = "acc"

var bg = context.Background()

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// follower stores the files of a root as a caller of Pull does: each file with
// its own state, and the one before it when Pull asks for its end.
type follower struct {
	*codex.Capture
	files map[string]*codex.Rollout
}

func follow(st session.Store, root string) *follower {
	return &follower{files: map[string]*codex.Rollout{}, Capture: &codex.Capture{
		Store: st, AccountID: account, Host: &session.HostInfo{Hostname: "h"}, Root: codex.Root(root)}}
}

func (f *follower) Files(time.Time) (codex.Listing, error) { return f.Root.ListAll() }

func (f *follower) End(ctx context.Context, rel string) (int, error) {
	if err := f.pull(rel); err != nil {
		return 0, err
	}
	r := f.files[rel]
	return r.FirstSeq + r.Lines, nil
}

func (f *follower) pull(rel string) error {
	if f.files[rel] == nil {
		f.files[rel] = codex.NewRollout(rel)
	}
	return f.Pull(bg, f.files[rel], f)
}

func (f *follower) pullAll(t testing.TB) {
	t.Helper()
	files, err := f.Root.List()
	must(t, err)
	for _, file := range files {
		if err := f.pull(file.Rel); err != nil {
			t.Fatalf("%s: %v", file.Rel, err)
		}
	}
}

// eachStore runs fn on every store, as capture opens it.
func eachStore(t *testing.T, fn func(t *testing.T, st session.Store)) {
	t.Helper()
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) { fn(t, linestore.Wrap(st)) })
}

// day is the folder of the files the tests write.
const day = "2026/12/23"

// rootWith is a Codex root with the recorded files.
func rootWith(t testing.TB, names ...string) string {
	t.Helper()
	root := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(root, day), 0o700))
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join("testdata", "rollouts", filepath.FromSlash(rollouts[name])))
		must(t, err)
		must(t, os.WriteFile(filepath.Join(root, relOf(name)), raw, 0o600))
	}
	return root
}

func relOf(name string) string {
	return filepath.Join(filepath.FromSlash(day), filepath.Base(rollouts[name]))
}

// madeUp is the text of a rollout of a thread: its session_meta, a
// turn_context and n lines, each with its number.
func madeUp(thread, created, cwd string, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `{"timestamp":%q,"ordinal":0,"type":"session_meta","payload":{"id":%q,"session_id":%q,"timestamp":%q,"cwd":%q}}`+"\n", created, thread, thread, created, cwd)
	b.WriteString(turn(cwd, "gpt-a"))
	b.WriteString(messages(created, 0, n))
	return b.String()
}

func turn(cwd, model string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-23T10:00:00Z","type":"turn_context","payload":{"cwd":%q,"model":%q}}`+"\n", cwd, model)
}

func messages(tag string, from, to int) string {
	var b strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, `{"timestamp":"2026-12-23T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"%s line %d"}]}}`+"\n", tag, i)
	}
	return b.String()
}

const (
	thread = "01a2b000-0000-7000-8000-000000000001"
	child  = "01a2b000-0000-7000-8000-000000000002"
)

func nameOf(at, id string) string { return "rollout-2026-12-23T" + at + "-" + id + ".jsonl" }

func write(t testing.TB, root, name, text string) string {
	t.Helper()
	rel := filepath.Join(filepath.FromSlash(day), name)
	must(t, os.MkdirAll(filepath.Join(root, day), 0o700))
	must(t, os.WriteFile(filepath.Join(root, rel), []byte(text), 0o600))
	return rel
}

func appendTo(t testing.TB, root, rel, text string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(root, rel), os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, err = f.WriteString(text)
	must(t, errors.Join(err, f.Close()))
}

// stored is the original texts of a transcript or a subagent, by seq.
func stored(t testing.TB, st session.Store, id, subagent string) map[int]string {
	t.Helper()
	out := map[int]string{}
	for from := 0; ; {
		page, err := st.OriginalLines(bg, session.OriginalQuery{AccountID: account, SessionID: id, SubagentID: subagent, FromSeq: from})
		must(t, err)
		if len(page) == 0 {
			return out
		}
		for _, l := range page {
			out[l.Seq], from = l.Original, l.Seq+1
		}
	}
}

// same fails unless the store holds these texts in this order, from seq 0.
func same(t testing.TB, what string, st session.Store, id, subagent string, texts ...string) {
	t.Helper()
	want := strings.Split(strings.TrimSuffix(strings.Join(texts, ""), "\n"), "\n")
	got := stored(t, st, id, subagent)
	if len(got) != len(want) {
		t.Fatalf("%s: %d lines are stored, want %d", what, len(got), len(want))
	}
	for i, text := range want {
		if got[i] != text {
			t.Fatalf("%s: line %d is\n%.200s\nwant\n%.200s", what, i, got[i], text)
		}
	}
}

func files(t testing.TB, st session.Store, id string) []session.RolloutFile {
	t.Helper()
	d, err := st.GetSession(bg, account, id)
	must(t, err)
	return codex.RecordedFiles(d)
}

func reason(err error) string {
	var s *codex.Stopped
	if errors.As(err, &s) {
		return s.Reason
	}
	return fmt.Sprint(err)
}

func readFile(t testing.TB, root, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, rel))
	must(t, err)
	return string(raw)
}

// Every recording is stored line by line as Codex wrote it: a thread as a
// session, a subagent under its root, a second file after the first.
func TestEachRecordingIsStoredAsWritten(t *testing.T) {
	eachStore(t, func(t *testing.T, st session.Store) {
		var names []string
		for name := range rollouts {
			if name != "f-resume" && name != "g-fork-parent-copy" { // the same files as a-plain and b-shell
				names = append(names, name)
			}
		}
		slices.Sort(names)
		root := rootWith(t, names...)
		f := follow(st, root)
		f.pullAll(t)

		texts, order := map[[2]string][]string{}, []string{}
		for _, name := range names {
			order = append(order, relOf(name))
		}
		slices.Sort(order)
		recorded := map[string]int{}
		for _, rel := range order {
			text := readFile(t, root, rel)
			first, _, _ := strings.Cut(text, "\n")
			p := decode(t, first).Map("payload")
			id, _ := p.String("id")
			session, _ := p.String("session_id")
			key := [2]string{session, ""}
			if id != session {
				key[1] = id
			}
			firstSeq := strings.Count(strings.Join(texts[key], ""), "\n")
			texts[key] = append(texts[key], text)
			list := files(t, st, session)
			at := slices.IndexFunc(list, func(e session2) bool { return e.Name == filepath.Base(rel) })
			if at < 0 || list[at].ThreadID != id || list[at].FirstSeq != firstSeq || len(list[at].Head) != 64 {
				t.Errorf("%s: rollout_files = %+v, want first_seq %d of %s", rel, list, firstSeq, id)
			}
			recorded[session]++
		}
		for key, parts := range texts {
			same(t, key[0]+" "+key[1], st, key[0], key[1], parts...)
		}
		for id, n := range recorded {
			if got := len(files(t, st, id)); got != n {
				t.Errorf("%s has %d rollout files, want %d", id, got, n)
			}
		}
		lines, err := st.TranscriptLines(bg, session.LineQuery{AccountID: account, SessionID: "01a29e97-d3eb-7fe2-9e26-6f17e92bd2ae", Limit: 1})
		must(t, err)
		if len(lines) != 1 || lines[0]["agent"] != "codex" || lines[0].Line()["type"] != "session_meta" {
			t.Errorf("the first line is %v", lines)
		}
	})
}

type session2 = session.RolloutFile

func TestTheRecordOfASessionSaysWhatTheFirstLineSays(t *testing.T) {
	st := linestore.Wrap(memsession.New())
	root := rootWith(t, "d-subagent-child")
	f := follow(st, root)
	f.Git = func(_ context.Context, dir string) (string, string) { return "https://github.com/x" + dir, "main" }
	f.pullAll(t)
	const parent = "01a29e9a-2fda-7690-8e3c-979d499c38ee"
	d, err := st.GetSession(bg, account, parent)
	must(t, err)
	if d["agent"] != "codex" || d["cwd"] != "/tmp/scratch/codex-scratch" || d["project_path"] != "/tmp/scratch/codex/scratch" || d["git_branch"] != "main" || d["host"] == nil {
		t.Errorf("session = %v", d)
	}
	if d["transcript_path"] != nil {
		t.Errorf("a subagent's file is the transcript: %v", d["transcript_path"])
	}
	if at := d["started_at"].(time.Time); !at.Equal(time.Date(2026, 12, 22, 16, 33, 57, 217e6, time.UTC)) {
		t.Errorf("started_at = %v", at)
	}
	info, err := os.Stat(filepath.Join(root, relOf("d-subagent-child")))
	must(t, err)
	if at := d["last_seen"].(time.Time); !at.Equal(info.ModTime()) {
		t.Errorf("last_seen = %v, want the file's %v", at, info.ModTime())
	}

	// What the record has already stays; only what is missing is filled in.
	later := time.Now().Add(time.Hour)
	must(t, st.UpsertSession(bg, session.Session{SessionID: thread, AccountID: account, Cwd: "/hook", LastSeen: later}))
	rel := write(t, root, nameOf("10-00-00", thread), madeUp(thread, "2026-12-23T10:00:00Z", "/work", 1))
	must(t, f.pull(rel))
	d, err = st.GetSession(bg, account, thread)
	must(t, err)
	if d["cwd"] != "/hook" || d["agent"] != "codex" || d["transcript_path"] != filepath.Join(root, rel) || !d["last_seen"].(time.Time).Equal(later) {
		t.Errorf("session = %v", d)
	}
}

func TestEachLineHasTheFolderItWasWrittenIn(t *testing.T) {
	root := t.TempDir()
	rel := write(t, root, nameOf("10-00-00", thread), madeUp(thread, "2026-12-23T10:00:00Z", "/one", 1)+turn("/two", "gpt-b")+messages("x", 0, 1))
	rec := &recorder{Store: linestore.Wrap(memsession.New())}
	must(t, follow(rec, root).pull(rel))
	if want := []string{"/one", "/one", "/one", "/two", "/two"}; !slices.Equal(rec.folders, want) {
		t.Errorf("folders = %v, want %v", rec.folders, want)
	}
}

// recorder keeps the folders of the lines written through it, and how many.
type recorder struct {
	session.Store
	folders []string
}

func (r *recorder) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	for _, l := range lines {
		r.folders = append(r.folders, l.Cwd)
	}
	return r.Store.UpsertTranscriptLines(ctx, lines)
}

func TestTheRepositoryIsStoredWithoutAPassword(t *testing.T) {
	for origin, want := range map[string]string{
		"https://me:secret@example.com/a.git": "https://example.com/a.git",
		"git@example.com:a/b.git":             "git@example.com:a/b.git",
	} {
		// From the first line, and from the folder when that names none.
		for from, git := range map[string]string{"first line": fmt.Sprintf(`,"git":{"repository_url":%q,"branch":"b"}`, origin), "folder": ""} {
			root, st := t.TempDir(), linestore.Wrap(memsession.New())
			text := `{"type":"session_meta","payload":{"id":"c","cwd":"/w"` + git + "}}\n"
			f := follow(st, root)
			f.Git = func(context.Context, string) (string, string) { return origin, "b" }
			must(t, f.pull(write(t, root, nameOf("10-00-00", "c"), text)))
			d, err := st.GetSession(bg, account, "c")
			must(t, err)
			if d["git_origin"] != want || d["git_branch"] != "b" {
				t.Errorf("%s from the %s: git_origin = %v, want %s", origin, from, d["git_origin"], want)
			}
		}
	}
}

// The second file asks for the first to be stored to its end before it.
func TestASecondFileOfAThreadFollowsTheFirst(t *testing.T) {
	eachStore(t, func(t *testing.T, st session.Store) {
		root := rootWith(t, "s-revert-first", "s-revert-second")
		f := follow(st, root)
		must(t, f.pull(relOf("s-revert-second")))
		const id = "01a2a34a-6bdd-7f51-95fc-a58e67e735c2"
		same(t, "the thread", st, id, "", readFile(t, root, relOf("s-revert-first")), readFile(t, root, relOf("s-revert-second")))
		d, err := st.GetSession(bg, account, id)
		must(t, err)
		if want := filepath.Join(root, relOf("s-revert-second")); d["transcript_path"] != want {
			t.Errorf("transcript_path = %v, want the newest file %s", d["transcript_path"], want)
		}
	})
}

func TestAPreviousFileThatCannotBeStoredHoldsTheNextOne(t *testing.T) {
	root := t.TempDir()
	write(t, root, nameOf("10-00-00", thread), `{"type":"other"}`+"\n")
	rel := write(t, root, nameOf("11-00-00", thread), madeUp(thread, "2026-12-23T11:00:00Z", "/w", 1))
	st := linestore.Wrap(memsession.New())
	f := follow(st, root)
	if err := f.pull(rel); reason(err) != codex.PreviousFile {
		t.Errorf("err = %v", err)
	}
	if n := len(stored(t, st, thread, "")); n != 0 {
		t.Errorf("%d lines are stored", n)
	}
}

// failing lets n writes through and fails the next one. With torn, the failed
// write has stored every second line, as an unordered write can.
type failing struct {
	session.Store
	left int
	torn bool
}

var errDown = errors.New("the store is down")

func (f *failing) fails() bool { f.left--; return f.left < 0 }

func (f *failing) UpsertSession(ctx context.Context, s session.Session) error {
	if f.fails() {
		return errDown
	}
	return f.Store.UpsertSession(ctx, s)
}

func (f *failing) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	if f.fails() {
		if f.torn {
			var some []session.TranscriptLine
			for i := 1; i < len(lines); i += 2 {
				some = append(some, lines[i])
			}
			if err := f.Store.UpsertTranscriptLines(ctx, some); err != nil {
				return err
			}
		}
		return errDown
	}
	return f.Store.UpsertTranscriptLines(ctx, lines)
}

// A process that ends at any write, and one that starts after it, leave what
// one process does.
func TestARestartAtAnyWriteLosesAndDoublesNothing(t *testing.T) {
	root := t.TempDir()
	one, two := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 520), madeUp(thread, "2026-12-23T11:00:00Z", "/w", 510)
	write(t, root, nameOf("10-00-00", thread), one)
	second := write(t, root, nameOf("11-00-00", thread), two)
	for _, torn := range []bool{false, true} {
		for n := 0; ; n++ {
			inner := linestore.Wrap(memsession.New())
			broken := &failing{Store: inner, left: n, torn: torn}
			err := follow(broken, root).pull(second)
			if broken.left >= 0 { // nothing failed any more
				must(t, err)
				if n < 6 {
					t.Fatalf("only %d writes", n)
				}
				break
			}
			if !errors.Is(err, errDown) {
				t.Fatalf("write %d: %v", n, err)
			}
			must(t, follow(inner, root).pull(second))
			same(t, fmt.Sprintf("after write %d, torn %v", n, torn), inner, thread, "", one, two)
		}
	}
	// The same state goes on after an error too.
	inner := linestore.Wrap(memsession.New())
	broken := &failing{Store: inner, left: 3}
	f := follow(broken, root)
	if err := f.pull(second); !errors.Is(err, errDown) {
		t.Fatal(err)
	}
	broken.left = 1000
	must(t, f.pull(second))
	same(t, "after an error", inner, thread, "", one, two)
}

// Lines that are stored are not written again.
func TestAStartWritesOnlyWhatIsMissing(t *testing.T) {
	eachStore(t, func(t *testing.T, st session.Store) {
		root := t.TempDir()
		text := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 1298)
		rel := write(t, root, nameOf("10-00-00", thread), text)
		must(t, follow(st, root).pull(rel))
		more := messages("more", 0, 3)
		appendTo(t, root, rel, more)
		rec := &recorder{Store: st}
		f := follow(rec, root)
		var fresh int
		f.Stored = func(_ *codex.Rollout, b codex.Batch) { fresh += len(b.Lines) }
		must(t, f.pull(rel))
		if len(rec.folders) != 3 || fresh != 3 {
			t.Errorf("%d lines were written, want 3, and %d are new, want 3", len(rec.folders), fresh)
		}
		same(t, "the thread", st, thread, "", text, more)
	})
}

// masked is an entry of rollout_files as a masked export leaves it.
func masked(e session.RolloutFile, thread, name, head bool) session.RolloutFile {
	if thread {
		e.ThreadID = "[REDACTED:pattern-1]"
	}
	if name {
		e.Name = "rollout-[REDACTED:pattern-1].jsonl"
	}
	if head {
		e.Head = "[REDACTED:pattern-2]"
	}
	return e
}

// An import can put another list in the place of rollout_files. Whatever it
// is, each line stays where it is and capture goes on, in the process that was
// running and in the next one.
func TestAReplacedListOfFilesNeitherDoublesNorMovesLines(t *testing.T) {
	one, two := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 5), madeUp(thread, "2026-12-23T11:00:00Z", "/w", 5)
	for name, change := range map[string]func(a, b session.RolloutFile) []session.RolloutFile{
		"the same":        func(a, b session.RolloutFile) []session.RolloutFile { return []session.RolloutFile{a, b} },
		"only the first":  func(a, b session.RolloutFile) []session.RolloutFile { return []session.RolloutFile{a} },
		"only the second": func(a, b session.RolloutFile) []session.RolloutFile { return []session.RolloutFile{b} },
		"heads masked":    maskAll(false, false, true),
		"names masked":    maskAll(false, true, false),
		"threads masked":  maskAll(true, false, false),
		"all masked":      maskAll(true, true, true),
		"name and head":   maskAll(false, true, true),
		"first, all masked": func(a, _ session.RolloutFile) []session.RolloutFile {
			return []session.RolloutFile{masked(a, true, true, true)}
		},
		"another file": func(session.RolloutFile, session.RolloutFile) []session.RolloutFile {
			return []session.RolloutFile{{ThreadID: child, Name: nameOf("09-00-00", child), Head: strings.Repeat("a", 64)}}
		},
	} {
		for _, gone := range []bool{false, true} { // whether the first file is off the disk by then
			for _, restart := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, gone %v, restart %v", name, gone, restart), func(t *testing.T) {
					root := t.TempDir()
					first, second := write(t, root, nameOf("10-00-00", thread), one), write(t, root, nameOf("11-00-00", thread), two)
					st := linestore.Wrap(memsession.New())
					f := follow(st, root)
					f.pullAll(t)
					was := files(t, st, thread)
					if len(was) != 2 {
						t.Fatalf("files = %v", was)
					}
					must(t, st.UpsertSession(bg, session.Session{SessionID: thread, AccountID: account, RolloutFiles: change(was[0], was[1])}))
					if gone {
						must(t, os.Remove(filepath.Join(root, first)))
					}
					if restart {
						f = follow(st, root)
					}
					more := messages("more", 0, 2)
					appendTo(t, root, second, more)
					f.pullAll(t)
					same(t, "the thread", st, thread, "", one, two, more)
					now := files(t, st, thread)
					for i, e := range was {
						if i == 0 && gone {
							continue
						}
						if n := slices.Index(now, e); n < 0 {
							t.Errorf("files = %+v, without %+v", now, e)
						}
					}
				})
			}
		}
	}
}

func maskAll(thread, name, head bool) func(a, b session.RolloutFile) []session.RolloutFile {
	return func(a, b session.RolloutFile) []session.RolloutFile {
		return []session.RolloutFile{masked(a, thread, name, head), masked(b, thread, name, head)}
	}
}

// The whole way: an export with patterns that hit names, threads and hashes is
// imported over the session, then capture goes on.
func TestCaptureGoesOnAfterAMaskedImport(t *testing.T) {
	st := linestore.Wrap(memsession.New())
	root := rootWith(t, "s-revert-first", "s-revert-second", "d-subagent-parent", "d-subagent-child")
	follow(st, root).pullAll(t)
	const id = "01a2a34a-6bdd-7f51-95fc-a58e67e735c2"
	// ids are hexadecimal too: 64 digits are a hash, "codex-tui" is text.
	res, err := export.Run(bg, st, account, export.Options{SessionIDs: []string{id}, Format: export.Zip, Out: filepath.Join(t.TempDir(), "s.zip"),
		RedactPatterns: []string{`[0-9a-f]{64}`, `rollout-2026`, `codex-tui`}})
	must(t, err)
	_, err = export.Import(bg, st, account, res.Path)
	must(t, err)
	if got := files(t, st, id); len(got) != 2 || !strings.Contains(got[0].Head, "REDACTED") || !strings.Contains(got[0].Name, "REDACTED") {
		t.Fatalf("the import left %+v", got)
	}
	before := stored(t, st, id, "")
	appendTo(t, root, relOf("s-revert-second"), messages("more", 0, 1))
	follow(st, root).pullAll(t)
	after := stored(t, st, id, "")
	if len(after) != len(before)+1 {
		t.Errorf("%d lines were stored and %d are, want one more", len(before), len(after))
	}
	for seq, text := range before {
		if a, b := decode(t, text), decode(t, after[seq]); a["type"] != b["type"] || a["timestamp"] != b["timestamp"] || a["ordinal"] != b["ordinal"] {
			t.Errorf("line %d was moved", seq)
		}
	}
	for _, e := range files(t, st, id) {
		if len(e.Head) != 64 {
			t.Errorf("a masked entry stays: %+v", e)
		}
	}
}

// A list from a machine that never had the first file puts the second at 0.
// The first has no place then, and nothing may go over the second.
func TestAnImportFromElsewhereLeavesNoRoomForAnOlderFile(t *testing.T) {
	one, two := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 5), madeUp(thread, "2026-12-23T11:00:00Z", "/w", 9)
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	second := write(t, root, nameOf("11-00-00", thread), two)
	must(t, follow(st, root).pull(second))
	first := write(t, root, nameOf("10-00-00", thread), one)
	f := follow(st, root)
	if err := f.pull(first); reason(err) != codex.OtherLines {
		t.Errorf("err = %v", err)
	}
	must(t, f.pull(second))
	same(t, "the thread", st, thread, "", two)
}

// What a rewritten file looks like, with the record as it was and as an
// import can leave it.
func TestAChangedFileStoresNothingMore(t *testing.T) {
	const created = "2026-12-23T10:00:00Z"
	text := madeUp(thread, created, "/w", 8)
	lines := strings.SplitAfter(text, "\n")
	migrated := strings.Replace(text, `"ordinal":0`, `"ordinal":0,"history_mode":"paginated"`, 1) + messages("more", 0, 9)
	for _, tc := range []struct{ name, text, want string }{
		{"another first line", migrated, codex.Rewritten},
		{"fewer lines", strings.Join(lines[:5], ""), codex.Shorter},
		{"fewer lines, then others", strings.Join(lines[:5], "") + messages("other", 0, 20), codex.Rewritten},
	} {
		for _, list := range []string{"kept", "head masked", "all masked", "lost"} {
			for _, restart := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, list %s, restart %v", tc.name, list, restart), func(t *testing.T) {
					root, st := t.TempDir(), linestore.Wrap(memsession.New())
					rel := write(t, root, nameOf("10-00-00", thread), text)
					f := follow(st, root)
					must(t, f.pull(rel))
					if restart {
						f = follow(st, root)
					}
					e := files(t, st, thread)[0]
					switch list {
					case "head masked":
						e = masked(e, false, false, true)
					case "all masked":
						e = masked(e, true, true, true)
					case "lost":
						e = session.RolloutFile{ThreadID: child, Name: nameOf("09-00-00", child), Head: strings.Repeat("a", 64)}
					}
					must(t, st.UpsertSession(bg, session.Session{SessionID: thread, AccountID: account, RolloutFiles: []session.RolloutFile{e}}))
					write(t, root, filepath.Base(rel), tc.text)
					for range 2 { // and it stays so
						if err := f.pull(rel); reason(err) != tc.want {
							t.Errorf("err = %v, want %s", err, tc.want)
						}
						same(t, "the thread", st, thread, "", text)
					}
				})
			}
		}
	}
}

// Forgetting the session is how a rewritten file is taken anew.
func TestAForgottenSessionIsTakenFromItsStart(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 3)
	rel := write(t, root, nameOf("10-00-00", thread), text)
	f := follow(st, root)
	must(t, f.pull(rel))
	_, err := st.DeleteSessions(bg, session.ForgetQuery{AccountID: account, SessionIDs: []string{thread}})
	must(t, err)
	changed := strings.Replace(text, `"ordinal":0`, `"ordinal":0,"history_mode":"paginated"`, 1)
	write(t, root, filepath.Base(rel), changed)
	if err := f.pull(rel); err != nil && reason(err) != codex.Rewritten {
		t.Fatal(err)
	}
	must(t, f.pull(rel))
	same(t, "the thread", st, thread, "", changed)
}

func TestAFileThatIsNoRolloutStoresNothing(t *testing.T) {
	meta := func(id, session, cwd string) string {
		return fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":%q}}`+"\n", id, session, cwd)
	}
	for name, text := range map[string]string{
		"another type":          `{"type":"response_item","payload":{"id":"a","session_id":"a","cwd":"/w"}}` + "\n",
		"not JSON":              "hello\n",
		"an empty line":         "\n" + madeUp(thread, "2026-12-23T10:00:00Z", "/w", 1),
		"no id":                 meta("", "", "/w"),
		"no folder":             meta(thread, thread, ""),
		"an id with a path":     meta("../x", "../x", "/w"),
		"a session with a path": meta(thread, "a/b", "/w"),
	} {
		t.Run(name, func(t *testing.T) {
			root, st := t.TempDir(), &recorder{Store: linestore.Wrap(memsession.New())}
			rel := write(t, root, nameOf("10-00-00", thread), text+messages("x", 0, 2))
			if err := follow(st, root).pull(rel); reason(err) != codex.NotARollout {
				t.Errorf("err = %v", err)
			}
			found, err := st.FindSessions(bg, session.SessionQuery{AccountID: account, Limit: 9})
			must(t, err)
			if len(st.folders)+len(found) != 0 {
				t.Errorf("stored %d lines and %v", len(st.folders), found)
			}
		})
	}
}

func TestAnUnfinishedLineIsWaitedFor(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 2)
	rel := write(t, root, nameOf("10-00-00", thread), text[:40])
	f := follow(st, root)
	if err := f.pull(rel); !errors.Is(err, codex.ErrUnfinished) {
		t.Fatalf("err = %v", err)
	}
	appendTo(t, root, rel, text[40:len(text)-10])
	must(t, f.pull(rel))
	if n := len(stored(t, st, thread, "")); n != 3 {
		t.Errorf("%d lines are stored, want 3", n)
	}
	appendTo(t, root, rel, text[len(text)-10:])
	must(t, f.pull(rel))
	same(t, "the thread", st, thread, "", text)
}

// The number of a line in its file is its seq, whatever stands in it.
func TestOddLinesKeepTheNumbers(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	head := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 0)
	long := strings.Replace(messages("long", 0, 1), "long line", strings.Repeat("y", 5<<20), 1)
	rel := write(t, root, nameOf("10-00-00", thread), head+"\n"+"not json\n"+`{"type":"a"}`+" \r\n"+"{\"type\":\"b\",\"x\":\"\xff\"}\n"+long+`{"type":"c"}`+"\n")
	must(t, follow(st, root).pull(rel))
	got := stored(t, st, thread, "")
	if _, has := got[2]; has || len(got) != 7 {
		t.Errorf("%d lines are stored: line 2 is empty", len(got))
	}
	if got[4] != `{"type":"a"}`+" \r" || got[6]+"\n" != long || got[7] != `{"type":"c"}` {
		t.Errorf("lines = %.60q %.60q %.60q", got[4], got[6], got[7])
	}
	docs, err := st.TranscriptLines(bg, session.LineQuery{AccountID: account, SessionID: thread, Limit: 9})
	must(t, err)
	if docs[2].Line()["raw"] != "not json" || docs[4].Line()["type"] != "b" {
		t.Errorf("lines = %v, %v", docs[2], docs[4])
	}
}

// nested is a value with n objects or arrays in one another.
func nested(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }

// A line that no document can hold, for another reason than its size, is left
// out and named. All others are stored, also those of the thread's next file.
func TestALineTheStoreCannotHoldIsPassed(t *testing.T) {
	eachStore(t, func(t *testing.T, st session.Store) {
		root := t.TempDir()
		tree := strings.Repeat(`{"children":[`, 95) + strings.Repeat(`]}`, 95)
		odd := []string{
			`{"type":"event_msg","payload":{"type":"x","a\u0000b":1}}`,
			`{"type":"event_msg","payload":{"type":"x","deep":` + nested(200) + `}}`,
			`{"timestamp":"2026-12-23T10:00:01Z","type":"event_msg","payload":{"type":"item_completed","item":{"id":"i1","type":"McpToolCall","server":"s","tool":"t","arguments":{},"result":{"content":[],"structured_content":` + tree + `},"status":"completed"}}}`,
			`{"type":"event_msg","payload":{"type":"x","deeper":` + nested(5000) + `}}`,
		}
		one := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 3) + odd[0] + "\n" + messages("a", 0, 40) + odd[1] + "\n" + odd[2] + "\n" + messages("b", 0, 800) + odd[3] + "\n" + messages("c", 0, 2)
		two := madeUp(thread, "2026-12-23T11:00:00Z", "/w", 3)
		sub := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/w"}}`+"\n", child, thread) + messages("sub", 0, 2) + odd[1] + "\n" + messages("sub", 2, 4)
		write(t, root, nameOf("10-00-00", thread), one)
		write(t, root, nameOf("10-30-00", child), sub)
		write(t, root, nameOf("11-00-00", thread), two)
		named := map[string][]int{}
		f := follow(st, root)
		f.Stored = func(r *codex.Rollout, b codex.Batch) { named[r.ThreadID] = append(named[r.ThreadID], b.TooLarge...) }
		f.pullAll(t)

		want := map[string][]int{}
		if strings.Contains(t.Name(), "mongosession") { // the store in memory takes them
			want = map[string][]int{thread: {5, 46, 47, 848}, child: {3}}
		}
		for id, part := range map[string]struct{ subagent, text string }{thread: {"", one + two}, child: {child, sub}} {
			if fmt.Sprint(named[id]) != fmt.Sprint(want[id]) {
				t.Errorf("%s: the lines %v were left out, want %v", id, named[id], want[id])
			}
			lines, got := strings.Split(strings.TrimSuffix(part.text, "\n"), "\n"), stored(t, st, thread, part.subagent)
			for seq, text := range lines {
				if has := got[seq] == text; has == slices.Contains(want[id], seq) {
					t.Fatalf("%s: line %d is stored: %v", id, seq, has)
				}
			}
			if len(got) != len(lines)-len(want[id]) {
				t.Errorf("%s: %d lines are stored of %d", id, len(got), len(lines))
			}
		}
		if n := len(files(t, st, thread)); n != 3 {
			t.Errorf("%d files are in the record, want 3", n)
		}
	})
}

// A subagent that names no session of its root goes under its parent; without
// one it is a thread of its own.
func TestASubagentIsPlacedByItsFirstLine(t *testing.T) {
	for name, tc := range map[string]struct{ payload, session, subagent string }{
		"another session":    {`"id":"c","session_id":"r","cwd":"/w"`, "r", "c"},
		"no session id":      {`"id":"c","cwd":"/w"`, "c", ""},
		"a spawned thread":   {`"id":"c","cwd":"/w","source":{"subagent":{"thread_spawn":{"parent_thread_id":"r"}}}`, "r", "c"},
		"a parent":           {`"id":"c","session_id":"c","parent_thread_id":"r","cwd":"/w","source":{"subagent":"review"}`, "r", "c"},
		"no parent known":    {`"id":"c","session_id":"c","cwd":"/w","source":{"subagent":"review"}`, "c", ""},
		"a fork by a person": {`"id":"c","session_id":"c","forked_from_id":"r","cwd":"/w","source":"cli"`, "c", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root, st := t.TempDir(), linestore.Wrap(memsession.New())
			text := `{"type":"session_meta","payload":{` + tc.payload + `}}` + "\n" + messages("x", 0, 1)
			must(t, follow(st, root).pull(write(t, root, nameOf("10-00-00", "c"), text)))
			same(t, "the file", st, tc.session, tc.subagent, text)
		})
	}
}

// While a folder cannot be told, nothing of its session is stored and no line that
// names it counts as looked at, also when the time is over just then.
func TestAFolderThatCannotBeToldStoresNothing(t *testing.T) {
	open := messages("before", 0, 3)
	for name, text := range map[string]string{
		"the first line": madeUp(thread, "2026-12-23T10:00:00Z", "/far", 1),
		"a later line":   madeUp(thread, "2026-12-23T10:00:00Z", "/work", 1) + open + turn("/far", "m") + messages("after", 0, 1),
	} {
		for _, answer := range []error{nil, codex.ErrExcluded} {
			for _, late := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %v, late %v", name, answer, late), func(t *testing.T) {
					root, st := t.TempDir(), linestore.Wrap(memsession.New())
					rel := write(t, root, nameOf("10-00-00", thread), text)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					told := false
					f := follow(st, root)
					f.Excluded = &codex.FolderRule{Judge: func(_ context.Context, dir string) (bool, error) {
						if dir != "/far" {
							return false, nil
						}
						if !told {
							if late {
								cancel()
							}
							return false, codex.ErrFolderUntold
						}
						return answer != nil, nil
					}}
					err := f.Pull(ctx, codex.NewRollout(rel), f)
					if err == nil || errors.Is(err, codex.ErrExcluded) || !late && codex.Failure(err) != codex.Unreadable {
						t.Errorf("err = %v", err)
					}
					look := &codex.Capture{Root: codex.Root(root), Excluded: f.Excluded}
					ev := session.Doc{"session_id": thread, "clued_agent": "codex", "cwd": "/work", "transcript_path": filepath.Join(root, rel)}
					if _, err := look.MayStoreEvent(ctx, ev, nil); err == nil || errors.Is(err, codex.ErrExcluded) {
						t.Errorf("event: %v", err)
					}
					if n := len(stored(t, st, thread, "")); n != 0 {
						t.Errorf("%d lines are stored", n)
					}
					told = true
					next := follow(st, root) // another process, with what the first ones kept
					next.Excluded = f.Excluded
					for _, looked := range []map[string]codex.Looked{f.Looked, look.Looked} {
						next.Looked = maps.Clone(looked)
						if _, err := (&codex.Capture{Root: codex.Root(root), Excluded: f.Excluded, Looked: looked}).MayStoreEvent(context.Background(), ev, nil); !errors.Is(err, answer) {
							t.Errorf("event after the answer: %v, want %v", err, answer)
						}
					}
					if err := next.pull(rel); !errors.Is(err, answer) {
						t.Errorf("err = %v, want %v", err, answer)
					}
					if answer == nil {
						same(t, "the thread", st, thread, "", text)
					} else if n := len(stored(t, st, thread, "")); n != 0 {
						t.Errorf("%d lines are stored of an excluded session", n)
					}
				})
			}
		}
	}
}

// Of many folders that do not answer, one is waited for, and an excluded one is found
// behind them.
func TestManyFoldersThatCannotBeTold(t *testing.T) {
	waits := 0
	rule := &codex.FolderRule{Judge: func(ctx context.Context, dir string) (bool, error) {
		if dir == "/secret" {
			return true, nil
		}
		if ctx.Err() == nil {
			waits++
		}
		return false, codex.ErrFolderUntold
	}}
	excluded, err := rule.Among(context.Background(), "/a", "/b", "/secret", "/c")
	if waits != 1 || !slices.Equal(excluded, []string{"/secret"}) || !errors.Is(err, codex.ErrFolderUntold) {
		t.Errorf("%d waits, excluded = %q, err = %v", waits, excluded, err)
	}
}

// byName is a rule that can always tell.
func byName(covers func(folder string) bool) *codex.FolderRule {
	return &codex.FolderRule{Judge: func(_ context.Context, folder string) (bool, error) { return covers(folder), nil }}
}

func TestAnExcludedFolderStoresNothing(t *testing.T) {
	excluded := byName(func(dir string) bool { return strings.HasPrefix(dir, "/secret") })
	normal := madeUp(thread, "2026-12-23T10:00:00Z", "/work", 1200)
	sub := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/work"}}`+"\n", child, thread) + messages("child", 0, 2)
	t.Run("from the first line", func(t *testing.T) {
		root, st := t.TempDir(), linestore.Wrap(memsession.New())
		f := follow(st, root)
		f.Excluded = excluded
		rel := write(t, root, nameOf("10-00-00", thread), madeUp(thread, "2026-12-23T10:00:00Z", "/secret/x", 2))
		if err := f.pull(rel); !errors.Is(err, codex.ErrExcluded) {
			t.Fatal(err)
		}
		if _, err := st.GetSession(bg, account, thread); !errors.Is(err, session.ErrNotFound) {
			t.Error("the session is stored")
		}
	})
	t.Run("a folder already in the file", func(t *testing.T) {
		root, st := t.TempDir(), linestore.Wrap(memsession.New())
		f := follow(st, root)
		f.Excluded = excluded
		rel := write(t, root, nameOf("10-00-00", thread), normal+turn("/secret", "m")+turn("/work", "m")+messages("back", 0, 2))
		if err := f.pull(rel); !errors.Is(err, codex.ErrExcluded) {
			t.Fatal(err)
		}
		if _, err := st.GetSession(bg, account, thread); !errors.Is(err, session.ErrNotFound) || len(stored(t, st, thread, "")) != 0 {
			t.Error("something is stored")
		}
	})
	t.Run("a folder that comes later", func(t *testing.T) {
		root, st := t.TempDir(), linestore.Wrap(memsession.New())
		f := follow(st, root)
		f.Excluded = excluded
		rel := write(t, root, nameOf("10-00-00", thread), normal)
		must(t, f.pull(rel))
		appendTo(t, root, rel, turn("/secret", "m")+messages("hidden", 0, 2)+turn("/work", "m")+messages("back", 0, 2))
		other := write(t, root, nameOf("10-00-01", child), sub)
		for _, r := range []string{rel, rel, other} { // its subagent too, in whatever folder
			if err := f.pull(r); !errors.Is(err, codex.ErrExcluded) {
				t.Fatal(err)
			}
		}
		next := follow(st, root)
		next.Excluded = excluded
		if err := next.pull(rel); !errors.Is(err, codex.ErrExcluded) {
			t.Fatal(err)
		}
		same(t, "the thread", st, thread, "", normal)
		if len(stored(t, st, thread, child)) != 0 {
			t.Error("the subagent is stored")
		}
	})
}

// A store that drops the session, for a rule of its own, gets no lines.
func TestASessionTheStoreDoesNotTakeIsReported(t *testing.T) {
	root := t.TempDir()
	rel := write(t, root, nameOf("10-00-00", thread), madeUp(thread, "2026-12-23T10:00:00Z", "/secret", 2))
	paths, _ := redact.NewPaths([]string{"/secret"})
	rec := &recorder{Store: linestore.Wrap(memsession.New())}
	if err := follow(redact.Wrap(rec, nil, paths), root).pull(rel); reason(err) != codex.NotTaken {
		t.Errorf("err = %v", err)
	}
	if len(rec.folders) != 0 {
		t.Error("lines were sent")
	}
}

// Capture that masks stores masked texts; the next start knows them again.
func TestMaskedLinesAreKnownAgain(t *testing.T) {
	key := "sk-" + strings.Repeat("a1", 15)
	root, inner := t.TempDir(), memsession.New()
	r, _ := redact.New([]string{`/w\w+`, `gpt-\w`})
	st := redact.Wrap(linestore.Wrap(inner), r, nil)
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/work", 1) + messages(key, 0, 1)
	rel := write(t, root, nameOf("10-00-00", thread), text)
	must(t, follow(st, root).pull(rel))
	before := stored(t, st, thread, "")
	if strings.Contains(before[3], key) || !strings.Contains(before[0], "REDACTED") {
		t.Fatalf("not masked: %v", before)
	}
	// Without the list the first line has to be found, too.
	must(t, st.UpsertSession(bg, session.Session{SessionID: thread, AccountID: account, RolloutFiles: []session.RolloutFile{{ThreadID: child, Name: "x", Head: "y"}}}))
	appendTo(t, root, rel, messages("more", 0, 1))
	must(t, follow(st, root).pull(rel))
	after := stored(t, st, thread, "")
	if len(after) != 5 || after[3] != before[3] {
		t.Errorf("lines = %v", after)
	}
}

// A first line that names the repository with a login is stored without it. The
// next start, and capture into a store that has an import of the session, know
// the file again, also when an earlier version stored the line as it is.
func TestAFirstLineWithALoginIsKnownAgain(t *testing.T) {
	const address, clean, mark = "https://me:hunter2@example.com/a.git", "https://example.com/a.git", "https://[REDACTED:url-login]@example.com/a.git"
	text := strings.Replace(madeUp(thread, "2026-12-23T10:00:00Z", "/work", 2), `"cwd":"/work"`,
		`"cwd":"/work","git":{"repository_url":"`+address+`","branch":"b"}`, 1) + messages("push to "+address, 0, 1)
	masked := strings.ReplaceAll(text, address, mark)
	r, _ := redact.New(nil)
	masking := func(st session.Store) session.Store { return redact.Wrap(linestore.Wrap(st), r, nil) }
	other := []session.RolloutFile{{ThreadID: child, Name: "x", Head: "y"}}
	for name, first := range map[string]func(session.Store) session.Store{
		"masked": masking, "as written": linestore.Wrap,
	} {
		t.Run(name, func(t *testing.T) {
			root, inner := t.TempDir(), memsession.New()
			rel := write(t, root, nameOf("10-00-00", thread), text)
			must(t, follow(first(inner), root).pull(rel))
			want := masked
			if name == "as written" {
				want = text
			}
			same(t, "at first", inner, thread, "", want)
			if d, _ := inner.GetSession(bg, account, thread); d["git_origin"] != clean {
				t.Errorf("git_origin = %v", d["git_origin"])
			}

			// A restart, with the list of files and without.
			st := masking(inner)
			more := []string{messages("more", 0, 1), messages("and more", 0, 1), messages("still more", 0, 1)}
			appendTo(t, root, rel, more[0])
			must(t, follow(st, root).pull(rel))
			must(t, st.UpsertSession(bg, session.Session{SessionID: thread, AccountID: account, RolloutFiles: other}))
			appendTo(t, root, rel, more[1])
			must(t, follow(st, root).pull(rel))
			same(t, "after a restart", inner, thread, "", want, more[0], more[1])

			// An export, its import elsewhere, and capture that goes on there.
			for _, format := range []string{export.Markdown, export.HTML, export.JSONL, export.Zip} {
				res, err := export.Run(bg, st, account, export.Options{SessionIDs: []string{thread}, Format: format, Out: filepath.Join(t.TempDir(), "s."+format)})
				must(t, err)
				raw, err := os.ReadFile(res.Path)
				must(t, err)
				if strings.Contains(string(raw), "hunter2") {
					t.Errorf("the %s export holds the password", format)
				}
				if format != export.Zip {
					continue
				}
				for _, files := range [][]session.RolloutFile{nil, other} {
					there := memsession.New()
					_, err = export.Import(bg, masking(there), account, res.Path)
					must(t, err)
					same(t, "the import", there, thread, "", masked, more[0], more[1])
					must(t, there.UpsertSession(bg, session.Session{SessionID: thread, AccountID: account, RolloutFiles: files}))
					copied := t.TempDir()
					write(t, copied, nameOf("10-00-00", thread), readFile(t, root, rel)+more[2])
					must(t, follow(masking(there), copied).pull(rel))
					same(t, "after the import", there, thread, "", masked, more[0], more[1], more[2])
				}
			}
		})
	}
}

func TestACopyOfAFileIsNotStoredTwice(t *testing.T) {
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 2)
	for name, copyRel := range map[string]string{
		"another time in the name": filepath.Join(filepath.FromSlash(day), nameOf("12-00-00", thread)),
		"another folder":           filepath.Join("2026", "12", "24", nameOf("10-00-00", thread)),
	} {
		t.Run(name, func(t *testing.T) {
			root, st := t.TempDir(), linestore.Wrap(memsession.New())
			rel := write(t, root, nameOf("10-00-00", thread), text)
			must(t, os.MkdirAll(filepath.Dir(filepath.Join(root, copyRel)), 0o700))
			must(t, os.WriteFile(filepath.Join(root, copyRel), []byte(text+messages("other", 0, 1)), 0o600))
			f := follow(st, root)
			must(t, f.pull(rel))
			if err := f.pull(copyRel); reason(err) != codex.Copied {
				t.Errorf("err = %v", err)
			}
			same(t, "the thread", st, thread, "", text)
		})
	}
	// A file that was moved goes on where it was.
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	must(t, follow(st, root).pull(write(t, root, nameOf("10-00-00", thread), text)))
	must(t, os.Remove(filepath.Join(root, day, nameOf("10-00-00", thread))))
	moved := write(t, root, nameOf("12-00-00", thread), text+messages("more", 0, 1))
	must(t, follow(st, root).pull(moved))
	same(t, "the thread", st, thread, "", text, messages("more", 0, 1))
}

// A folder that goes away during the walk is like one that is not there: a part
// of its files would look like all of them.
func TestListAllOfAFolderThatGoesAway(t *testing.T) {
	const days = 400
	root := filepath.Join(t.TempDir(), "sessions")
	for i := range days {
		dir := filepath.Join(root, fmt.Sprint(i))
		must(t, os.MkdirAll(dir, 0o700))
		must(t, os.WriteFile(filepath.Join(dir, "rollout-2026-12-23T10-00-00-01a2b000-0000-7000-8000-000000000001.jsonl"), nil, 0o600))
	}
	began := time.Now()
	if all, err := codex.Root(root).ListAll(); err != nil || len(all.Files) != days {
		t.Fatalf("%d files, %v", len(all.Files), err)
	}
	took := time.Since(began)
	for i := range 40 {
		away := make(chan error)
		go func() {
			time.Sleep(took * time.Duration(i) / 40)
			away <- os.Rename(root, root+".away")
		}()
		all, err := codex.Root(root).ListAll()
		must(t, <-away)
		if n := len(all.Files); err != nil || n != 0 && n != days {
			t.Fatalf("%d of %d files, %v", n, days, err)
		}
		must(t, os.Rename(root+".away", root))
	}
}

func TestLimitsSamplePicksTheNewestTokenCount(t *testing.T) {
	count := func(at string, used int) codex.Line {
		var v any
		must(t, json.Unmarshal(fmt.Appendf(nil, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"model_context_window":1000,"last_token_usage":{"total_tokens":%d},"total_token_usage":{"total_tokens":1,"input_tokens":1}}}}`, at, used), &v))
		return codex.Line{Value: v, Cwd: "/w" + fmt.Sprint(used), Model: "gpt-x"}
	}
	empty := codex.Line{Value: map[string]any{"type": "event_msg", "timestamp": "2026-12-23T10:03:00Z", "payload": map[string]any{"type": "token_count"}}}
	r := &codex.Rollout{Meta: codex.Meta{SessionID: "s", ThreadID: "s"}}
	now := time.Date(2026, 12, 23, 10, 5, 0, 0, time.UTC)
	in, at, ok := codex.LimitsSample(r, []codex.Line{count("2026-12-23T10:01:00Z", 100), count("2026-12-23T10:02:00Z", 200), empty}, now)
	if !ok || in.SessionID != "s" || in.Cwd != "/w200" || in.Model["id"] != "gpt-x" || in.ContextWindow["used_percentage"] != 20.0 ||
		!at.Equal(time.Date(2026, 12, 23, 10, 2, 0, 0, time.UTC)) {
		t.Errorf("sample = %+v, %v, %v", in, at, ok)
	}
	if agent := in.Event(now)["clued_agent"]; agent != session.AgentCodex {
		t.Errorf("clued_agent = %v", agent)
	}
	for name, tc := range map[string]struct {
		r     *codex.Rollout
		lines []codex.Line
	}{
		"older than a heartbeat": {r, []codex.Line{count("2026-12-23T09:59:59Z", 1)}},
		"no time":                {r, []codex.Line{count("", 1)}},
		"no count":               {r, []codex.Line{empty}},
		"nothing":                {r, nil},
		"a subagent's":           {&codex.Rollout{Meta: codex.Meta{SessionID: "s", ThreadID: "c", Subagent: true}}, []codex.Line{count("2026-12-23T10:02:00Z", 1)}},
	} {
		if in, _, ok := codex.LimitsSample(tc.r, tc.lines, now); ok {
			t.Errorf("%s: %+v", name, in)
		}
	}
}

func TestRootOpensNothingOutsideIt(t *testing.T) {
	base := t.TempDir()
	root := codex.Root(filepath.Join(base, "sessions"))
	name := nameOf("10-00-00", thread)
	inside := filepath.Join(string(root), "2026", name)
	outside := filepath.Join(base, "sessions-evil", name)
	for _, p := range []string{inside, outside} {
		must(t, os.MkdirAll(filepath.Dir(p), 0o700))
		must(t, os.WriteFile(p, []byte("x\n"), 0o600))
	}
	must(t, os.Symlink(outside, filepath.Join(string(root), "2026", nameOf("11-00-00", thread))))
	must(t, os.Symlink(filepath.Dir(outside), filepath.Join(string(root), "out")))
	must(t, os.Symlink(string(root), filepath.Join(base, "link")))

	for _, p := range []string{outside, filepath.Join(string(root), "..", "sessions-evil", name), string(root) + "/../sessions-evil/" + name,
		filepath.Join(string(root), "2026", nameOf("11-00-00", thread)), filepath.Join(string(root), "out", name), "2026/" + name, "", string(root)} {
		if rel, err := root.Rel(p); err == nil {
			t.Errorf("Rel(%q) = %q", p, rel)
		}
	}
	for _, p := range []string{inside, filepath.Join(base, "link", "2026", name), string(root) + "/2026/../2026/" + name} {
		if rel, err := root.Rel(p); err != nil || rel != filepath.Join("2026", name) {
			t.Errorf("Rel(%q) = %q, %v", p, rel, err)
		}
	}
	if rel, err := codex.Root(filepath.Join(base, "link")).Rel(inside); err != nil || rel != filepath.Join("2026", name) {
		t.Errorf("through a link: %q, %v", rel, err)
	}
	if rel, err := root.Rel(filepath.Join(string(root), "2027", name)); err != nil || rel != filepath.Join("2027", name) {
		t.Errorf("a file that does not exist yet: %q, %v", rel, err)
	}
	for _, rel := range []string{"../sessions-evil/" + name, filepath.Join("2026", nameOf("11-00-00", thread)), filepath.Join("out", name), "2026", outside} {
		if f, err := root.Open(rel); err == nil {
			f.Close()
			t.Errorf("Open(%q) opened it", rel)
		}
	}
	f, err := root.Open(filepath.Join("2026", name))
	must(t, err)
	f.Close()
	if _, err := root.Open("2026/none"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v", err)
	}

	list, err := root.List()
	must(t, err)
	var rels []string
	for _, l := range list {
		rels = append(rels, l.Rel)
	}
	if want := []string{filepath.Join("2026", name)}; !slices.Equal(rels, want) {
		t.Errorf("List = %v, want %v", rels, want)
	}
	if list, err := codex.Root(filepath.Join(base, "none")).List(); err != nil || len(list) != 0 {
		t.Errorf("a root that is not there: %v, %v", list, err)
	}
}

func TestNamesSayTheThread(t *testing.T) {
	for name, want := range map[string]string{
		filepath.Base(rollouts["a-plain"]):         "01a29e97-953d-7812-9df1-ab437bcfe0f7",
		filepath.Base(rollouts["s-revert-second"]): "01a2a34a-6bdd-7f51-95fc-a58e67e735c2",
		"rollout-x.jsonl":                          "",
		nameOf("10-00-00", thread) + ".zst":        "",
		"notes.jsonl":                              "",
	} {
		if got, ok := codex.ThreadOf(name); got != want || ok != (want != "") {
			t.Errorf("ThreadOf(%s) = %q, %v", name, got, ok)
		}
	}
	a, b := relOf("s-revert-first"), relOf("s-revert-second")
	list, err := codex.Root(rootWith(t, "s-revert-second", "a-plain", "s-revert-first")).List()
	must(t, err)
	if got := codex.OfThread(list, "01a2a34a-6bdd-7f51-95fc-a58e67e735c2"); !reflect.DeepEqual(got, []string{a, b}) {
		t.Errorf("OfThread = %v", got)
	}
}

// With Past a session was last seen at its last dated line. Otherwise the time
// of the file says it, as it always did for the daemon.
func TestPastFilesAreDatedByTheirLines(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 1, 0, time.UTC)
	for text, want := range map[string]time.Time{
		madeUp(thread, "2026-12-23T09:00:00Z", "/w", 1):                                               at,
		madeUp(thread, "2026-12-23T09:00:00Z", "/w", 1) + "{}\nno JSON\n\n":                           at,
		madeUp(thread, "2026-12-23T09:00:00Z", "/w", 1) + `{"timestamp":"2026-12-23T11:00:00Z","half`: at,
	} {
		for _, past := range []bool{true, false} {
			root, st := t.TempDir(), linestore.Wrap(memsession.New())
			rel := write(t, root, nameOf("09-00-00", thread), text)
			f := follow(st, root)
			f.Past = past
			must(t, f.pull(rel))
			d, err := st.GetSession(bg, account, thread)
			must(t, err)
			info, err := os.Stat(filepath.Join(root, rel))
			must(t, err)
			if want := map[bool]time.Time{true: want, false: info.ModTime()}[past]; !d["last_seen"].(time.Time).Equal(want) {
				t.Errorf("past %v: last seen %v, want %v, after %q", past, d["last_seen"], want, text[len(text)-20:])
			}
		}
	}
}

// Appends, restarts, failed writes, new files and replaced lists in any order.
func TestNoOrderOfEventsLosesOrDoublesALine(t *testing.T) {
	for seed := range int64(200) {
		rnd := rand.New(rand.NewSource(seed))
		root := t.TempDir()
		inner := linestore.Wrap(memsession.New())
		var texts []string
		var rels []string
		var log []string
		newFile := func() {
			n := len(rels)
			at := fmt.Sprintf("%02d-00-00", 10+n)
			text := madeUp(thread, "2026-12-23T"+strings.ReplaceAll(at, "-", ":")+"Z", "/w", rnd.Intn(4))
			rels = append(rels, write(t, root, nameOf(at, thread), text))
			texts = append(texts, text)
		}
		newFile()
		st := &failing{Store: inner, left: 1 << 30}
		f := follow(st, root)
		for range 14 {
			op := rnd.Intn(8)
			log = append(log, fmt.Sprint(op))
			switch op {
			case 0, 1:
				more := messages(fmt.Sprint(rnd.Int()), 0, 1+rnd.Intn(3))
				appendTo(t, root, rels[len(rels)-1], more)
				texts[len(texts)-1] += more
			case 2:
				if len(rels) < 4 {
					newFile()
				}
			case 3:
				f = follow(st, root)
			case 4, 5:
				st.left, st.torn = 1<<30, rnd.Intn(2) == 0
				if rnd.Intn(2) == 0 {
					st.left = rnd.Intn(4)
				}
				rel := rels[rnd.Intn(len(rels))]
				if err := f.pull(rel); err != nil && !errors.Is(err, errDown) {
					t.Fatalf("seed %d after %v: %s: %v", seed, log, filepath.Base(rel), err)
				}
			case 6, 7:
				if _, err := inner.GetSession(bg, account, thread); err != nil {
					continue
				}
				var list []session.RolloutFile
				for _, e := range files(t, inner, thread) {
					if rnd.Intn(3) > 0 {
						list = append(list, masked(e, rnd.Intn(2) == 0, rnd.Intn(2) == 0, rnd.Intn(2) == 0))
					}
				}
				if len(list) == 0 {
					list = []session.RolloutFile{{ThreadID: child, Name: nameOf("09-00-00", child), Head: strings.Repeat("a", 64)}}
				}
				must(t, inner.UpsertSession(bg, session.Session{SessionID: thread, AccountID: account, RolloutFiles: list}))
			}
		}
		st.left = 1 << 30
		for _, rel := range rels {
			if err := f.pull(rel); err != nil {
				t.Fatalf("seed %d after %v: %s: %v", seed, log, filepath.Base(rel), err)
			}
		}
		same(t, fmt.Sprintf("seed %d %v", seed, log), inner, thread, "", texts...)
	}
}

// The seqs after a file belong to the next file of its thread, once that is
// stored.
func TestAFileThatGrowsIntoTheNextOneStops(t *testing.T) {
	one, two := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 5), madeUp(thread, "2026-12-23T11:00:00Z", "/w", 5)
	for _, listed := range []bool{true, false} {
		for _, restart := range []bool{true, false} {
			root, st := t.TempDir(), linestore.Wrap(memsession.New())
			first := write(t, root, nameOf("10-00-00", thread), one)
			write(t, root, nameOf("11-00-00", thread), two)
			f := follow(st, root)
			f.pullAll(t)
			if !listed {
				must(t, st.UpsertSession(bg, session.Session{SessionID: thread, AccountID: account, RolloutFiles: files(t, st, thread)[:1]}))
			}
			if restart {
				f = follow(st, root)
				must(t, f.pull(first))
			}
			appendTo(t, root, first, messages("late", 0, 2))
			for range 2 {
				if err := f.pull(first); reason(err) != codex.OtherLines {
					t.Errorf("listed %v, restart %v: %v", listed, restart, err)
				}
			}
			same(t, "the thread", st, thread, "", one, two)
		}
	}
}

func TestASubagentOfAnExcludedSessionIsNotStoredBeforeIt(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	rel := write(t, root, nameOf("10-00-00", thread), madeUp(thread, "2026-12-23T10:00:00Z", "/work", 2))
	sub := func(id string) string {
		return fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/work"}}`+"\n", id, thread)
	}
	f := follow(st, root)
	f.Excluded = byName(func(dir string) bool { return dir == "/secret" })
	must(t, f.pull(write(t, root, nameOf("10-00-01", child), sub(child))))
	appendTo(t, root, rel, turn("/secret", "m"))
	const other = "01a2b000-0000-7000-8000-000000000003"
	if err := f.pull(write(t, root, nameOf("10-00-02", other), sub(other))); !errors.Is(err, codex.ErrExcluded) {
		t.Errorf("err = %v", err)
	}
	if len(stored(t, st, thread, other)) != 0 {
		t.Error("it is stored")
	}
}

// One file in an excluded folder ends the whole session, its own thread's or a
// subagent's, whichever is read first and in every process.
func TestASubagentInAnExcludedFolderEndsTheSession(t *testing.T) {
	const sibling = "01a2b000-0000-7000-8000-000000000003"
	excluded := byName(func(dir string) bool { return dir == "/secret" })
	sub := func(id, cwd string) string {
		return fmt.Sprintf(`{"timestamp":"2026-12-23T10:00:05Z","type":"session_meta","payload":{"id":%q,"session_id":%q,"timestamp":"2026-12-23T10:00:05Z","cwd":%q}}`+"\n", id, thread, cwd) + messages(id, 0, 2)
	}
	for name, hidden := range map[string]string{
		"from its first line": sub(child, "/secret"),
		"later":               sub(child, "/work") + turn("/secret", "m"),
	} {
		t.Run(name, func(t *testing.T) {
			root, st := t.TempDir(), linestore.Wrap(memsession.New())
			start := func() *follower {
				f := follow(st, root)
				f.Excluded = excluded
				return f
			}
			text := madeUp(thread, "2026-12-23T10:00:00Z", "/work", 2)
			rel := write(t, root, nameOf("10-00-00", thread), text)
			f := start()
			must(t, f.pull(rel))
			sub1 := write(t, root, nameOf("10-00-05", child), hidden)
			sub2 := write(t, root, nameOf("10-00-06", sibling), sub(sibling, "/work"))
			if err := f.pull(sub1); !errors.Is(err, codex.ErrExcluded) {
				t.Fatal(err)
			}
			appendTo(t, root, rel, messages("the helper's answer", 0, 1))
			for i, f := range []*follower{f, start(), start()} {
				for _, r := range [][]string{{rel, sub2}, {rel, sub2}, {sub2, rel}}[i] {
					if err := f.pull(r); !errors.Is(err, codex.ErrExcluded) {
						t.Errorf("process %d, %s: %v", i+1, r, err)
					}
				}
			}
			same(t, "the thread", st, thread, "", text)
			for _, id := range []string{child, sibling} {
				if n := len(stored(t, st, thread, id)); n != 0 {
					t.Errorf("%d lines of %s are stored", n, id)
				}
			}
			// Another session of that time is not touched.
			const other = "01a2b000-0000-7000-8000-000000000004"
			must(t, start().pull(write(t, root, nameOf("10-00-01", other), madeUp(other, "2026-12-23T10:00:01Z", "/work", 1))))
		})
	}
}

// The start of a thread is known only from its first file: without that one, a
// subagent's file can be older than all that is left of the thread.
func TestAnExcludedSubagentIsFoundWithoutTheFirstFile(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	secret := fmt.Sprintf(`{"timestamp":"2026-12-20T10:00:05Z","type":"session_meta","payload":{"id":%q,"session_id":%q,"timestamp":"2026-12-20T10:00:05Z","cwd":"/secret"}}`+"\n", child, thread)
	old := filepath.Join(root, write(t, root, nameOf("10-00-05", child), secret))
	at := time.Date(2026, 12, 20, 10, 0, 5, 0, time.UTC)
	must(t, os.Chtimes(old, at, at))
	later := write(t, root, nameOf("11-00-00", thread+"_01a2b000-0000-7000-8000-000000000009"), madeUp(thread, "2026-12-23T11:00:00Z", "/work", 2))
	f := follow(st, root)
	f.Excluded = byName(func(dir string) bool { return dir == "/secret" })
	if err := f.pull(later); !errors.Is(err, codex.ErrExcluded) {
		t.Errorf("err = %v, want ErrExcluded", err)
	}
	if n := len(stored(t, st, thread, "")); n != 0 {
		t.Errorf("%d lines are stored", n)
	}
}

// The other files are looked through before new lines of a file that has its
// place already, too.
func TestAnExcludedSubagentThatComesLaterIsFoundFirst(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/work", 2)
	rel := write(t, root, nameOf("10-00-00", thread), text)
	f := follow(st, root)
	f.Excluded = byName(func(dir string) bool { return dir == "/secret" })
	must(t, f.pull(rel))
	write(t, root, nameOf("10-00-05", child), fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/secret"}}`+"\n", child, thread))
	appendTo(t, root, rel, messages("the helper's answer", 0, 1))
	if err := f.pull(rel); !errors.Is(err, codex.ErrExcluded) {
		t.Errorf("err = %v, want ErrExcluded", err)
	}
	same(t, "the thread", st, thread, "", text)
}

// A look for one session says nothing of the new lines of a file of another.
func TestALookForAnotherSessionIsNoLook(t *testing.T) {
	const other = "01a2b000-0000-7000-8000-000000000003"
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	f := follow(st, root)
	f.Excluded = byName(func(dir string) bool { return dir == "/secret" })
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/work", 1)
	rel := write(t, root, nameOf("10-00-00", thread), text)
	sub := write(t, root, nameOf("10-00-05", child), fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/work"}}`+"\n", child, thread))
	must(t, errors.Join(f.pull(sub), f.pull(rel)))
	appendTo(t, root, sub, turn("/secret", "m"))
	must(t, f.pull(write(t, root, nameOf("10-00-01", other), madeUp(other, "2026-12-23T10:00:00Z", "/work", 1))))
	appendTo(t, root, rel, messages("later", 0, 1))
	if err := f.pull(rel); !errors.Is(err, codex.ErrExcluded) {
		t.Errorf("err = %v, want ErrExcluded", err)
	}
	same(t, "the thread", st, thread, "", text)
}

// The whole part of a file that is not stored is looked through before any of
// it is stored, not each batch before it goes.
func TestABacklogBeforeAnExcludedFolderIsNotStored(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/work", 1)
	rel := write(t, root, nameOf("10-00-00", thread), text)
	f := follow(st, root)
	f.Excluded, f.Chunk = byName(func(dir string) bool { return dir == "/secret" }), 1000
	must(t, f.pull(rel))
	appendTo(t, root, rel, messages("backlog", 0, 50)+turn("/secret", "m"))
	if err := f.pull(rel); !errors.Is(err, codex.ErrExcluded) {
		t.Errorf("err = %v, want ErrExcluded", err)
	}
	same(t, "the thread", st, thread, "", text)
}

// A look that runs out of time sends nothing, and the next one goes on where
// it ended.
func TestALookThatIsCutOffGoesOn(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/work", 1)
	rel := write(t, root, nameOf("10-00-00", thread), text)
	f := follow(st, root)
	f.Excluded = byName(func(string) bool { return false })
	must(t, f.pull(rel))
	more := messages("later", 0, 1)
	appendTo(t, root, rel, more)
	write(t, root, nameOf("10-00-05", child), fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"session_id":%q,"cwd":"/first"}}`+"\n", child, thread)+
		turn("/a", "m")+turn("/b", "m")+turn("/c", "m"))
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	var seen []string
	f.Excluded = byName(func(dir string) bool {
		if seen = append(seen, dir); dir == "/a" {
			cancel()
		}
		return false
	})
	if err := f.Pull(ctx, f.files[rel], f); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want Canceled", err)
	}
	same(t, "the thread", st, thread, "", text)
	next := follow(st, root) // another process, with what the first one kept
	next.Excluded, next.Looked, next.files = f.Excluded, f.Looked, f.files
	must(t, next.pull(rel))
	must(t, next.pull(rel))
	same(t, "the thread", st, thread, "", text, more)
	if want := []string{"/first", "/a", "/b", "/c"}; !slices.Equal(seen, want) {
		t.Errorf("the folders asked about = %v, want %v", seen, want)
	}
}

// Two processes can store one file at a time, as the backfill beside the
// daemon.
func TestTwoCapturesOfOneFile(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	texts := []string{madeUp(thread, "2026-12-23T10:00:00Z", "/w", 2)}
	rel := write(t, root, nameOf("10-00-00", thread), texts[0])
	a, b := follow(st, root), follow(st, root)
	must(t, a.pull(rel))
	for i := range 6 {
		texts = append(texts, messages(fmt.Sprint(i), 0, i))
		appendTo(t, root, rel, texts[len(texts)-1])
		must(t, []*follower{b, a, a}[i%3].pull(rel))
	}
	must(t, errors.Join(a.pull(rel), b.pull(rel)))
	same(t, "the thread", st, thread, "", texts...)
}

// asked counts the reads of stored lines. With lost set, a write of lines is
// stored and its answer does not come.
type asked struct {
	session.Store
	reads   int
	batches []int
	lost    bool
}

func (a *asked) OriginalLines(ctx context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	a.reads++
	return a.Store.OriginalLines(ctx, q)
}

func (a *asked) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	a.batches = append(a.batches, len(lines))
	if err := a.Store.UpsertTranscriptLines(ctx, lines); err != nil || !a.lost {
		return err
	}
	return errDown
}

// The lines after the cursor are the file's own when an answer got lost. They
// are written again, without a search for the file's place.
func TestAnAnswerThatIsLostCostsNoNewPlace(t *testing.T) {
	root, st := t.TempDir(), &asked{Store: linestore.Wrap(memsession.New())}
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 2000)
	rel := write(t, root, nameOf("10-00-00", thread), text)
	f := follow(st, root)
	must(t, f.pull(rel))
	if st.reads > 4 {
		t.Errorf("a new file took %d reads", st.reads)
	}
	more := messages("more", 0, 3)
	appendTo(t, root, rel, more)
	st.lost = true
	if err := f.pull(rel); !errors.Is(err, errDown) {
		t.Fatal(err)
	}
	st.lost, st.reads, st.batches = false, 0, nil
	must(t, f.pull(rel))
	if st.reads != 1 || !slices.Equal(st.batches, []int{3}) {
		t.Errorf("%d reads and batches of %v, want one of each", st.reads, st.batches)
	}
	same(t, "the thread", st, thread, "", text, more)

	// Any other line there is not the file's.
	appendTo(t, root, rel, messages("own", 0, 1))
	must(t, st.UpsertTranscriptLines(bg, []session.TranscriptLine{{SessionID: thread, AccountID: account, Seq: 2005, Agent: "codex", Cwd: "/w", Line: map[string]any{"a": "b"}, Original: `{"a":"b"}`}}))
	if err := f.pull(rel); reason(err) != codex.Rewritten {
		t.Errorf("err = %v, want %s", err, codex.Rewritten)
	}
}

func TestChunkBoundsABatch(t *testing.T) {
	root, st := t.TempDir(), &asked{Store: linestore.Wrap(memsession.New())}
	text := madeUp(thread, "2026-12-23T10:00:00Z", "/w", 10)
	f := follow(st, root)
	f.Chunk = 1
	f.Stored = func(r *codex.Rollout, _ codex.Batch) {
		if r.Lines == 3 {
			f.Chunk = 0
		}
	}
	must(t, f.pull(write(t, root, nameOf("10-00-00", thread), text)))
	if !slices.Equal(st.batches, []int{1, 1, 1, 9}) {
		t.Errorf("batches = %v", st.batches)
	}
	same(t, "the thread", st, thread, "", text)
}
