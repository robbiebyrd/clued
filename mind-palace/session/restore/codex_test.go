package restore_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/restore"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const (
	thread = "01a2b000-0000-7000-8000-000000000001"
	child  = "01a2b000-0000-7000-8000-000000000002"
	fork   = "01a2b000-0000-7000-8000-000000000003"
	fork2  = "01a2b000-0000-7000-8000-000000000004"
)

// secret is what the api-key rule masks: with a mark that is longer.
const secret = "sk-abcdefghijklmnopqrstuvwx"

// files are the texts of rollout files by their path below a sessions folder.
type files map[string]string

func relOf(name string) string {
	return filepath.FromSlash(strings.ReplaceAll(name[8:18], "-", "/") + "/" + name)
}

func nameOf(at, id string) string { return "rollout-2026-12-20T" + at + "-" + id + ".jsonl" }

func (f files) write(t testing.TB, root string) {
	t.Helper()
	for rel, text := range f {
		path := filepath.Join(root, rel)
		must(t, os.MkdirAll(filepath.Dir(path), 0o700))
		must(t, os.WriteFile(path, []byte(text), 0o600))
	}
}

// tree is every file below root, with its text.
func tree(t testing.TB, root string) files {
	t.Helper()
	out := files{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		raw, err := os.ReadFile(path)
		out[rel] = string(raw)
		return err
	})
	if !errors.Is(err, fs.ErrNotExist) {
		must(t, err)
	}
	return out
}

func wantTree(t testing.TB, root string, want files) {
	t.Helper()
	got := tree(t, root)
	if !maps.Equal(got, want) {
		t.Errorf("the folder has %v, want %v, each as it was", sizes(got), sizes(want))
	}
}

func sizes(f files) map[string]int {
	out := map[string]int{}
	for rel, text := range f {
		out[rel] = len(text)
	}
	return out
}

// store is a store with the files captured, as the backfill does it.
func (f files) store(t testing.TB) session.Store {
	t.Helper()
	return f.into(t, linestore.Wrap(memsession.New()))
}

func (f files) into(t testing.TB, st session.Store) session.Store {
	t.Helper()
	root := t.TempDir()
	f.write(t, root)
	stats, err := backfill.RunCodex(ctx, &codex.Capture{Store: st, AccountID: account, Root: codex.Root(root)}, nil)
	must(t, err)
	if len(stats.Stopped) != 0 || stats.LeftOut != 0 || stats.Files != len(f) {
		t.Fatalf("backfill = %+v", stats)
	}
	return st
}

// masking is a store that masks what it is given.
func masking(t testing.TB) session.Store {
	t.Helper()
	r, errs := redact.New([]string{`/private/[a-z]+`, `same-size-word-12345`})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	return redact.Wrap(linestore.Wrap(memsession.New()), r, nil)
}

func restoreCodex(st session.Store, id, root string) (restore.Result, error) {
	return restore.Session(ctx, st, account, restore.Args{SessionID: id, DefaultProjectsDir: "/nowhere", CodexSessionsDir: root}, "/nowhere")
}

// refused fails unless the restore names these causes, and leaves root as it was.
func refused(t testing.TB, st session.Store, id, root string, causes ...string) {
	t.Helper()
	before := tree(t, root)
	_, statErr := os.Stat(root)
	res, err := restoreCodex(st, id, root)
	if err == nil {
		t.Fatalf("restored: %+v", res)
	}
	for _, cause := range causes {
		if !strings.Contains(err.Error(), cause) {
			t.Errorf("err = %v, want %q in it", err, cause)
		}
	}
	wantTree(t, root, before)
	if _, err := os.Stat(root); (err == nil) != (statErr == nil) {
		t.Errorf("the folder was made or is gone: %v", err)
	}
}

// meta is the first line of a file; base is its history_base.
func meta(id, root, at, cwd, base string) string {
	at = "2026-12-20T" + strings.ReplaceAll(at, "-", ":") + "Z"
	return fmt.Sprintf(`{"timestamp":%q,"ordinal":0,"type":"session_meta","payload":{"id":%q,"session_id":%q,"timestamp":%q,"cwd":%q,"history_base":%s}}`+"\n", at, id, root, at, cwd, base)
}

func messages(from, to int, text string) string {
	var b strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, `{"timestamp":"2026-12-20T12:00:00Z","ordinal":%d,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"%s <%d> & \u00e9"}]}}`+"\n", i, text, i)
	}
	return b.String()
}

// unescaped is a text without an escape, which masking writes in another way.
func unescaped(text string) string { return strings.ReplaceAll(text, `\u00e9`, "e") }

// baseOf is the history_base of a file that goes on from the end of text.
func baseOf(id, text string) string {
	return fmt.Sprintf(`{"thread_id":%q,"end_ordinal_exclusive":%d,"end_byte_offset":%d}`, id, strings.Count(text, "\n"), len(text))
}

func simple(id, at string, n int) string {
	return meta(id, id, at, "/w", "null") + messages(1, n, "text of "+id)
}

// recording is the files of one recorded scenario.
func recording(t testing.TB, scenario string) files {
	t.Helper()
	out := files{}
	paths, err := filepath.Glob(filepath.Join("..", "agents", "codex", "testdata", "rollouts", scenario, "*.jsonl"))
	must(t, err)
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		must(t, err)
		out[relOf(filepath.Base(path))] = string(raw)
	}
	if len(out) == 0 {
		t.Fatal("no recording")
	}
	return out
}

// Every recorded rollout comes back byte for byte under its name and day, with
// the subagents, the other files of its thread and the parent of a fork.
func TestCodexRecordingsComeBackByteForByte(t *testing.T) {
	scenarios, err := os.ReadDir(filepath.Join("..", "agents", "codex", "testdata", "rollouts"))
	must(t, err)
	if len(scenarios) < 22 {
		t.Fatalf("%d scenarios", len(scenarios))
	}
	for _, s := range scenarios {
		t.Run(s.Name(), func(t *testing.T) {
			sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
				want := recording(t, s.Name())
				st := want.into(t, linestore.Wrap(inner))
				ids := map[string]files{}
				for rel, text := range want {
					id, _ := codex.ThreadOf(filepath.Base(rel))
					if s.Name() == "d-subagent" {
						id = "01a29e9a-2fda-7690-8e3c-979d499c38ee"
					}
					if ids[id] == nil {
						ids[id] = files{}
					}
					ids[id][rel] = text
				}
				if s.Name() == "g-fork" {
					ids["01a29e9a-ac38-7c41-9e06-cf02024ccf8a"] = want
				}
				for id, want := range ids {
					root := filepath.Join(t.TempDir(), "codex", "sessions")
					res, err := restoreCodex(st, id, root)
					must(t, err)
					wantTree(t, root, want)
					size := 0
					for _, text := range want {
						size += len(text)
					}
					if res.FilesWritten != len(want) || res.BytesWritten != size || res.ResumeCommand != "codex resume "+id || res.Notice != "" || res.Missing == nil {
						t.Errorf("result = %+v", res)
					}
					var paths []string
					for _, f := range res.Files {
						paths = append(paths, f.Path)
						if text := want[relOf(filepath.Base(f.Path))]; f.Unchanged || !strings.Contains(text[:strings.IndexByte(text, '\n')], f.ThreadID) {
							t.Errorf("file = %+v", f)
						}
					}
					var all []string
					for _, rel := range slices.Sorted(maps.Keys(want)) {
						all = append(all, filepath.Join(root, rel))
					}
					if !slices.Equal(paths, all) {
						t.Errorf("files = %v, want %v", paths, all)
					}
				}
			})
		})
	}
}

// New files and folders are the user's alone, and a file has the time of its
// last line, so that nothing takes an old session for one of today.
func TestCodexFilesArePrivateAndOld(t *testing.T) {
	name := nameOf("10-00-00", thread)
	st := files{relOf(name): simple(thread, "10-00-00", 3)}.store(t)
	home := t.TempDir()
	root := filepath.Join(home, "codex", "sessions")
	_, err := restoreCodex(st, thread, root)
	must(t, err)
	for path := filepath.Join(root, relOf(name)); path != home; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		must(t, err)
		want := fs.FileMode(0o700)
		if !info.IsDir() {
			want = 0o600
			if at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC); !info.ModTime().Equal(at) {
				t.Errorf("modified at %v, want %v", info.ModTime(), at)
			}
		}
		if got := info.Mode().Perm(); got != want && runtime.GOOS != "windows" {
			t.Errorf("%s has the mode %o, want %o", path, got, want)
		}
	}
}

// A line that is longer than a page, more lines than one, and a carriage return
// before the newline.
func TestCodexLongFilesComeBack(t *testing.T) {
	name := nameOf("10-00-00", thread)
	text := simple(thread, "10-00-00", 1300) + messages(1300, 1302, strings.Repeat("long ", 1<<20)) +
		strings.Replace(messages(1302, 1303, "x"), "\n", " \r\n", 1)
	want := files{relOf(name): text}
	st := want.store(t)
	root := t.TempDir()
	_, err := restoreCodex(st, thread, root)
	must(t, err)
	wantTree(t, root, want)
}

// forks is a thread, a fork of it, and a fork of the fork.
func forks() (all files, parent, one, two string) {
	parent = simple(thread, "10-00-00", 4)
	one = meta(fork, fork, "11-00-00", "/w", baseOf(thread, parent)) + messages(5, 7, "one")
	two = meta(fork2, fork2, "12-00-00", "/w", baseOf(fork, one)) + messages(9, 11, "two")
	// The ordinals of a fork go on from its parent's.
	two = strings.Replace(two, `"end_ordinal_exclusive":3`, `"end_ordinal_exclusive":7`, 1)
	return files{
		relOf(nameOf("10-00-00", thread)): parent, relOf(nameOf("11-00-00", fork)): one, relOf(nameOf("12-00-00", fork2)): two,
	}, parent, one, two
}

func TestCodexForkBringsEveryAncestor(t *testing.T) {
	all, parent, _, _ := forks()
	st := all.store(t)
	root := t.TempDir()
	_, err := restoreCodex(st, fork2, root)
	must(t, err)
	wantTree(t, root, all)

	// A session of its own brings only itself.
	root = t.TempDir()
	_, err = restoreCodex(st, thread, root)
	must(t, err)
	wantTree(t, root, files{relOf(nameOf("10-00-00", thread)): parent})
}

// An ancestor that is on disk is not missing: it stays as it is, also when it
// went on since, and those before it are still looked for.
func TestCodexAncestorOnDiskStays(t *testing.T) {
	all, parent, one, two := forks()
	st := all.store(t)
	root := t.TempDir()
	longer := one + messages(7, 9, "since")
	files{relOf(nameOf("11-00-00", fork)): longer}.write(t, root)
	res, err := restoreCodex(st, fork2, root)
	must(t, err)
	wantTree(t, root, files{relOf(nameOf("10-00-00", thread)): parent, relOf(nameOf("11-00-00", fork)): longer, relOf(nameOf("12-00-00", fork2)): two})
	if res.FilesWritten != 2 || len(res.Files) != 2 {
		t.Errorf("result = %+v", res)
	}

	// It need not be in the store then, and may be compressed.
	_, err = st.DeleteSessions(ctx, session.ForgetQuery{AccountID: account, SessionIDs: []string{thread, fork}})
	must(t, err)
	root = t.TempDir()
	disk := files{relOf(nameOf("10-00-00", thread)): parent, relOf(nameOf("11-00-00", fork)) + ".zst": compressed(t, one)}
	disk.write(t, root)
	_, err = restoreCodex(st, fork2, root)
	must(t, err)
	disk[relOf(nameOf("12-00-00", fork2))] = two
	wantTree(t, root, disk)

	// One that a fork takes nothing from still has to be there.
	st = files{relOf(nameOf("11-00-00", fork)): meta(fork, fork, "11-00-00", "/w", `{"thread_id":"`+thread+`","end_byte_offset":0}`)}.store(t)
	root = t.TempDir()
	refused(t, st, fork, root, "never captured")
	files{relOf(nameOf("10-00-00", thread)): parent}.write(t, root)
	_, err = restoreCodex(st, fork, root)
	must(t, err)

	// One that ends before the offset is of no use to Codex.
	st = files{relOf(nameOf("12-00-00", fork2)): two}.store(t)
	root = t.TempDir()
	files{relOf(nameOf("10-00-00", thread)): parent, relOf(nameOf("11-00-00", fork)): one[:strings.LastIndex(strings.TrimSpace(one), "\n")+1]}.write(t, root)
	refused(t, st, fork2, root, nameOf("12-00-00", fork2), fork, "ends there")
}

func compressed(t testing.TB, text string) string {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	must(t, err)
	defer enc.Close()
	return string(enc.EncodeAll([]byte(text), nil))
}

func TestCodexAncestorNeverCaptured(t *testing.T) {
	all, _, _, _ := forks()
	st := all.store(t)
	_, err := st.DeleteSessions(ctx, session.ForgetQuery{AccountID: account, SessionIDs: []string{thread}})
	must(t, err)
	refused(t, st, fork2, filepath.Join(t.TempDir(), "sessions"), nameOf("11-00-00", fork), thread, "never captured")
}

// A fork of an ancestor that lost lines since: Codex would not open it.
func TestCodexAncestorTooShort(t *testing.T) {
	all, parent, _, _ := forks()
	all[relOf(nameOf("10-00-00", thread))] = parent[:strings.LastIndex(strings.TrimSpace(parent), "\n")+1]
	refused(t, all.store(t), fork, filepath.Join(t.TempDir(), "sessions"), nameOf("11-00-00", fork), thread, "ends there")
}

func TestCodexUnreadableBase(t *testing.T) {
	for _, base := range []string{`{}`, `"x"`, `{"thread_id":"../x","end_byte_offset":1}`, `{"thread_id":"` + thread + `","end_byte_offset":-1}`, `{"thread_id":"[REDACTED:pattern-1]"}`} {
		st := files{relOf(nameOf("10-00-00", fork)): meta(fork, fork, "10-00-00", "/w", base)}.store(t)
		refused(t, st, fork, filepath.Join(t.TempDir(), "sessions"), "history_base")
	}
	// A file that goes on from itself.
	st := files{relOf(nameOf("10-00-00", fork)): meta(fork, fork, "10-00-00", "/w", `{"thread_id":"`+fork+`","end_byte_offset":10}`)}.store(t)
	refused(t, st, fork, filepath.Join(t.TempDir(), "sessions"), nameOf("10-00-00", fork))
}

// edit writes a line of a thread's transcript again.
func edit(t testing.TB, st session.Store, seq int, change func(*session.TranscriptLine)) {
	t.Helper()
	page, err := st.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: thread, FromSeq: seq, Limit: 1})
	must(t, err)
	docs, err := st.TranscriptLines(ctx, session.LineQuery{AccountID: account, SessionID: thread, Offset: seq, Limit: 1})
	must(t, err)
	l := session.TranscriptLine{SessionID: thread, AccountID: account, Agent: session.AgentCodex, Cwd: "/w", Seq: seq,
		Line: docs[0]["line"], Original: page[0].Original}
	change(&l)
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{l}))
}

// lacking is a store without some lines, as when they were too large for it.
type lacking struct {
	session.Store
	seqs []int
}

func (s lacking) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	var refused []int
	lines = slices.DeleteFunc(slices.Clone(lines), func(l session.TranscriptLine) bool {
		if slices.Contains(s.seqs, l.Seq) {
			refused = append(refused, l.Seq)
			return true
		}
		return false
	})
	if err := s.Store.UpsertTranscriptLines(ctx, lines); err != nil || refused == nil {
		return err
	}
	return session.LinesTooLarge{Seqs: refused}
}

func TestCodexRefusesAFileThatIsNotWhole(t *testing.T) {
	first, second := nameOf("10-00-00", thread), nameOf("11-00-00", thread+"_"+child)
	one := simple(thread, "10-00-00", 5)
	two := meta(thread, thread, "11-00-00", "/w", baseOf(thread, one)) + messages(5, 8, "two")
	all := files{relOf(first): one, relOf(second): two, relOf(nameOf("10-30-00", child)): meta(child, thread, "10-30-00", "/w", "null") + messages(1, 3, "sub")}
	list := func(change func([]session.RolloutFile) []session.RolloutFile) func(*testing.T, session.Store) {
		return func(t *testing.T, st session.Store) {
			d, err := st.GetSession(ctx, account, thread)
			must(t, err)
			must(t, st.UpsertSession(ctx, session.Session{SessionID: thread, AccountID: account, LastSeen: time.Now(), RolloutFiles: change(codex.RecordedFiles(d))}))
		}
	}
	at := func(files []session.RolloutFile, name string) *session.RolloutFile {
		return &files[slices.IndexFunc(files, func(f session.RolloutFile) bool { return f.Name == name })]
	}
	for _, c := range []struct {
		name   string
		lack   []int
		change func(*testing.T, session.Store)
		causes []string
	}{
		{"a line that was too large", []int{2}, nil, []string{"line 3 of " + first, "not stored"}},
		{"the last line before the next file", []int{4}, nil, []string{"line 5 of " + first, "not stored"}},
		{"a line in the second file", []int{7}, nil, []string{"line 3 of " + second, "not stored"}},
		{"a line without its text", nil, func(t *testing.T, st session.Store) {
			edit(t, st, 3, func(l *session.TranscriptLine) { l.Original = "" })
		}, []string{"line 4 of " + first, "without its original text"}},
		{"a text of two lines", nil, func(t *testing.T, st session.Store) {
			edit(t, st, 3, func(l *session.TranscriptLine) { l.Original = strings.Replace(l.Original, ",", ",\n", 1) })
		}, []string{"line 4 of " + first}},
		{"no list", nil, func(t *testing.T, st session.Store) {
			_, err := st.DeleteSessions(ctx, session.ForgetQuery{AccountID: account, SessionIDs: []string{thread}})
			must(t, err)
			must(t, st.UpsertSession(ctx, session.Session{SessionID: thread, AccountID: account, Agent: session.AgentCodex, LastSeen: time.Now()}))
		}, []string{"no rollout file", "backfill --codex"}},
		{"a list without the first file", nil, list(func(l []session.RolloutFile) []session.RolloutFile {
			return slices.DeleteFunc(l, func(f session.RolloutFile) bool { return f.Name == first })
		}), []string{"seq 0", "list"}},
		{"a list without the second file", nil, list(func(l []session.RolloutFile) []session.RolloutFile {
			return slices.DeleteFunc(l, func(f session.RolloutFile) bool { return f.Name == second })
		}), []string{"seq 5", "list"}},
		{"a list without the subagent", nil, list(func(l []session.RolloutFile) []session.RolloutFile {
			return slices.DeleteFunc(l, func(f session.RolloutFile) bool { return f.ThreadID == child })
		}), []string{child, "list"}},
		{"a list with the subagent alone", nil, list(func(l []session.RolloutFile) []session.RolloutFile {
			return slices.DeleteFunc(l, func(f session.RolloutFile) bool { return f.ThreadID == thread })
		}), []string{"list"}},
		{"a file without lines", nil, list(func(l []session.RolloutFile) []session.RolloutFile {
			return append(l, session.RolloutFile{ThreadID: fork, Name: nameOf("12-00-00", fork)})
		}), []string{nameOf("12-00-00", fork), "no line"}},
		{"another first seq", nil, list(func(l []session.RolloutFile) []session.RolloutFile {
			at(l, second).FirstSeq = 6
			return l
		}), []string{second, "first line"}},
		{"another head", nil, list(func(l []session.RolloutFile) []session.RolloutFile {
			at(l, first).Head = strings.Repeat("a", 64)
			return l
		}), []string{first, "first line"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := all.into(t, lacking{linestore.Wrap(memsession.New()), c.lack})
			if c.change != nil {
				c.change(t, st)
			}
			refused(t, st, thread, filepath.Join(t.TempDir(), "sessions"), c.causes...)
		})
	}
}

// What a list of files names comes from an import or another machine.
func TestCodexRefusesUnsafeNames(t *testing.T) {
	good := nameOf("10-00-00", thread)
	for _, c := range []struct{ name, cause string }{
		{"../../../../" + good, "name"},
		{"/etc/passwd", "name"},
		{"passwd", "name"},
		{"", "name"},
		{good + ".zst", "name"},
		{"rollout-2026-12-20T10-00-00-[REDACTED:pattern-1].jsonl", "name"},
		{"[REDACTED:pattern-1]", "name"},
		{"rollout-2026-13-40T10-00-00-" + thread + ".jsonl", "name"},
		{"rollout-2026-12-20T10-00-00-" + thread + "/../x.jsonl", "name"},
		{nameOf("10-00-00", child), "thread"},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := files{relOf(good): simple(thread, "10-00-00", 3)}.store(t)
			d, err := st.GetSession(ctx, account, thread)
			must(t, err)
			list := codex.RecordedFiles(d)
			list[0].Name = c.name
			must(t, st.UpsertSession(ctx, session.Session{SessionID: thread, AccountID: account, LastSeen: time.Now(), RolloutFiles: list}))
			outer := t.TempDir()
			refused(t, st, thread, filepath.Join(outer, "a", "sessions"), c.cause)
			wantTree(t, outer, files{})
		})
	}
	// An id that the resume command would take for an option.
	const option = "--dangerously-bypass"
	st := files{relOf(nameOf("10-00-00", option)): simple(option, "10-00-00", 3)}.store(t)
	refused(t, st, option, filepath.Join(t.TempDir(), "sessions"), "name")
	// Two entries of one name.
	st = files{relOf(good): simple(thread, "10-00-00", 3)}.store(t)
	d, err := st.GetSession(ctx, account, thread)
	must(t, err)
	list := codex.RecordedFiles(d)
	list = append(list, list[0])
	list[1].FirstSeq = 1
	must(t, st.UpsertSession(ctx, session.Session{SessionID: thread, AccountID: account, LastSeen: time.Now(), RolloutFiles: list}))
	refused(t, st, thread, filepath.Join(t.TempDir(), "sessions"), "twice")
}

func TestCodexFollowsNoSymlink(t *testing.T) {
	name := nameOf("10-00-00", thread)
	st := files{relOf(name): simple(thread, "10-00-00", 3)}.store(t)
	for _, link := range []string{"2026", "2026/12", "2026/12/20", "2026/12/20/" + name, "2026/12/20/" + name + ".zst"} {
		for _, inside := range []bool{false, true} {
			t.Run(fmt.Sprint(link, " inside ", inside), func(t *testing.T) {
				outer := t.TempDir()
				root := filepath.Join(outer, "sessions")
				target := filepath.Join(outer, "elsewhere")
				if inside {
					target = filepath.Join(root, "elsewhere")
				}
				must(t, os.MkdirAll(target, 0o700))
				path := filepath.Join(root, filepath.FromSlash(link))
				must(t, os.MkdirAll(filepath.Dir(path), 0o700))
				rel, err := filepath.Rel(filepath.Dir(path), target)
				must(t, err)
				if err := os.Symlink(rel, path); err != nil {
					t.Skip(err)
				}
				_, err = restoreCodex(st, thread, root)
				if err == nil || !strings.Contains(err.Error(), filepath.Base(path)) {
					t.Errorf("err = %v", err)
				}
				for _, dir := range []string{target, outer} {
					entries, err := os.ReadDir(dir)
					must(t, err)
					if dir == target && len(entries) != 0 {
						t.Errorf("it wrote %v", entries)
					}
				}
			})
		}
	}
	// The folder itself is the user's to choose.
	real, root := t.TempDir(), filepath.Join(t.TempDir(), "sessions")
	if err := os.Symlink(real, root); err != nil {
		t.Skip(err)
	}
	_, err := restoreCodex(st, thread, root)
	must(t, err)
	wantTree(t, real, files{relOf(name): simple(thread, "10-00-00", 3)})
}

func TestCodexExistingFiles(t *testing.T) {
	name, sub := nameOf("10-00-00", thread), nameOf("10-30-00", child)
	one, two := simple(thread, "10-00-00", 5), meta(child, thread, "10-30-00", "/w", "null")+messages(1, 3, "sub")
	st := files{relOf(name): one, relOf(sub): two}.store(t)

	for _, c := range []struct {
		name string
		disk files
	}{
		{"plain", files{relOf(name): one}},
		{"compressed", files{relOf(name) + ".zst": compressed(t, one)}},
		{"in another folder", files{filepath.Join("2026", "12", "21", name): one}},
	} {
		t.Run("the same content "+c.name, func(t *testing.T) {
			root := t.TempDir()
			c.disk.write(t, root)
			var path string
			for rel := range c.disk {
				path = filepath.Join(root, rel)
			}
			before, err := os.Stat(path)
			must(t, err)
			res, err := restoreCodex(st, thread, root)
			must(t, err)
			after, err := os.Stat(path)
			must(t, err)
			if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
				t.Error("the file was written again")
			}
			want := maps.Clone(c.disk)
			want[relOf(sub)] = two
			wantTree(t, root, want)
			if res.FilesWritten != 1 || res.BytesWritten != len(two) || len(res.Files) != 2 || res.Files[0] != (restore.File{Path: path, ThreadID: thread, Unchanged: true}) {
				t.Errorf("result = %+v", res)
			}
			// Again: nothing is written.
			if res, err := restoreCodex(st, thread, root); err != nil || res.FilesWritten != 0 || res.ResumeCommand != "codex resume "+thread {
				t.Errorf("again: %+v, %v", res, err)
			}
			wantTree(t, root, want)
		})
	}
	other := strings.Replace(one, "text", "texx", 1)
	for name, disk := range map[string]files{
		"another text":            {relOf(name): other},
		"more lines":              {relOf(name): one + messages(5, 6, "x")},
		"fewer lines":             {relOf(name): one[:len(one)/2]},
		"an empty file":           {relOf(name): ""},
		"compressed":              {relOf(name) + ".zst": compressed(t, other)},
		"compressed and longer":   {relOf(name) + ".zst": compressed(t, one+one)},
		"not zstd":                {relOf(name) + ".zst": one},
		"in another folder":       {filepath.Join("2026", "12", "21", name): other},
		"the subagent's":          {relOf(sub): other},
		"the same and compressed": {relOf(name): one, relOf(name) + ".zst": compressed(t, other)},
	} {
		t.Run("other content "+name, func(t *testing.T) {
			root := t.TempDir()
			disk.write(t, root)
			refused(t, st, thread, root, "is there already", ".jsonl")
		})
	}
	t.Run("a folder of that name", func(t *testing.T) {
		root := t.TempDir()
		must(t, os.MkdirAll(filepath.Join(root, relOf(name)), 0o700))
		refused(t, st, thread, root, name)
	})
	t.Run("a file where a folder goes", func(t *testing.T) {
		root := t.TempDir()
		files{"2026": "x"}.write(t, root)
		refused(t, st, thread, root, "2026")
	})
}

// failing gives an error from the nth read of the texts on, or calls a function
// before that read.
type failing struct {
	session.Store
	n, reads int
	before   func()
}

func (f *failing) OriginalLines(ctx context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	f.reads++
	if f.reads == f.n {
		if f.before == nil {
			f.n++
			return nil, errors.New("the store is down")
		}
		f.before()
	}
	return f.Store.OriginalLines(ctx, q)
}

// A failure at any read leaves no file and no folder behind, and changes none.
func TestCodexFailureInTheMiddleLeavesNothing(t *testing.T) {
	all, _, _, _ := forks()
	st := all.store(t)
	count := &failing{Store: st, n: -1}
	_, err := restoreCodex(count, fork2, t.TempDir())
	must(t, err)
	if count.reads < 9 {
		t.Fatalf("only %d reads", count.reads)
	}
	for n := 1; n <= count.reads; n++ {
		root := filepath.Join(t.TempDir(), "codex", "sessions")
		refused(t, &failing{Store: st, n: n}, fork2, root, "the store is down")
		if _, err := os.Stat(filepath.Dir(root)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("read %d: its folder is still there", n)
		}
	}
	// With a file and folders that were there.
	for n := 1; n <= count.reads; n++ {
		root := t.TempDir()
		files{filepath.Join("2026", "12", "20", "notes.txt"): "x"}.write(t, root)
		refused(t, &failing{Store: st, n: n}, fork2, root, "the store is down")
	}
	// Cancelled while it writes.
	for n := 1; n <= count.reads; n++ {
		root := filepath.Join(t.TempDir(), "sessions")
		stop, cancel := context.WithCancel(ctx)
		_, err := restore.Session(stop, &failing{Store: st, n: n, before: cancel}, account, restore.Args{SessionID: fork2, CodexSessionsDir: root}, "")
		if !errors.Is(err, context.Canceled) {
			t.Errorf("read %d: err = %v", n, err)
		}
		wantTree(t, root, files{})
		cancel()
	}
}

// A file that comes while the others are written is not overwritten, and those
// that have their names already go again.
func TestCodexFileThatComesMeanwhile(t *testing.T) {
	all, _, _, _ := forks()
	st := all.store(t)
	last := nameOf("12-00-00", fork2)
	count := &failing{Store: st, n: -1}
	_, err := restoreCodex(count, fork2, t.TempDir())
	must(t, err)
	root := t.TempDir()
	theirs := files{relOf(last): "theirs"}
	_, err = restoreCodex(&failing{Store: st, n: count.reads, before: func() { theirs.write(t, root) }}, fork2, root)
	if err == nil || !strings.Contains(err.Error(), last) {
		t.Errorf("err = %v", err)
	}
	wantTree(t, root, theirs)
}

// A file system without hard links, such as one of a USB stick: the files get
// their names in another way, and none is overwritten either.
func TestCodexWithoutHardLinks(t *testing.T) {
	all, _, _, _ := forks()
	st := all.store(t)
	restore.WithoutLinks(t, func() {})
	root := t.TempDir()
	_, err := restoreCodex(st, fork2, root)
	must(t, err)
	wantTree(t, root, all)

	root = t.TempDir()
	theirs := files{relOf(nameOf("12-00-00", fork2)): "theirs"}
	restore.WithoutLinks(t, func() { theirs.write(t, root) })
	if _, err := restoreCodex(st, fork2, root); err == nil || !strings.Contains(err.Error(), "not overwritten") {
		t.Errorf("err = %v", err)
	}
	wantTree(t, root, theirs)
}

// The stored lines can be written again between the check and the writing.
func TestCodexLinesThatChangeMeanwhile(t *testing.T) {
	name := nameOf("10-00-00", thread)
	st := files{relOf(name): simple(thread, "10-00-00", 5)}.store(t)
	count := &failing{Store: st, n: -1}
	_, err := restoreCodex(count, thread, t.TempDir())
	must(t, err)
	change := &failing{Store: st, n: count.reads, before: func() {
		edit(t, st, 3, func(l *session.TranscriptLine) {
			l.Original = strings.Replace(l.Original, "text", "texx", 1)
			l.Line = map[string]any{"raw": l.Original}
			l.Original = `{"raw":` + fmt.Sprintf("%q", l.Original) + `}`
		})
	}}
	root := filepath.Join(t.TempDir(), "sessions")
	if _, err := restoreCodex(change, thread, root); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("err = %v", err)
	}
	wantTree(t, root, files{})

	// Lines that came since the check are left out.
	st = files{relOf(name): simple(thread, "10-00-00", 5)}.store(t)
	more := &failing{Store: st, n: count.reads, before: func() {
		must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: thread, AccountID: account, Seq: 5, Agent: session.AgentCodex, Cwd: "/w", Line: map[string]any{"a": 1.0}, Original: `{"a":1}`}}))
	}}
	root = t.TempDir()
	_, err = restoreCodex(more, thread, root)
	must(t, err)
	wantTree(t, root, files{relOf(name): simple(thread, "10-00-00", 5)})
}

func TestCodexMaskedSessionIsRestoredWithANotice(t *testing.T) {
	name := nameOf("10-00-00", thread)
	text := meta(thread, thread, "10-00-00", "/private/folder", "null") + unescaped(messages(1, 3, "the key "+secret)) + messages(3, 4, "plain")
	st := files{relOf(name): text}.into(t, masking(t))
	root := t.TempDir()
	res, err := restoreCodex(st, thread, root)
	must(t, err)
	want := strings.NewReplacer(secret, "[REDACTED:api-key]", "/private/folder", "[REDACTED:pattern-1]").Replace(text)
	wantTree(t, root, files{relOf(name): want})
	if !strings.Contains(res.Notice, "3 lines") || !strings.Contains(res.Notice, "[REDACTED:") || res.ResumeCommand != "codex resume "+thread {
		t.Errorf("result = %+v", res)
	}
}

// Codex would read another part of the file than the fork went on from.
func TestCodexRefusesAMaskedAncestor(t *testing.T) {
	parent := simple(thread, "10-00-00", 3) + messages(3, 4, secret)
	child := meta(fork, fork, "11-00-00", "/w", baseOf(thread, parent)) + messages(5, 7, "one")
	all := files{relOf(nameOf("10-00-00", thread)): parent, relOf(nameOf("11-00-00", fork)): child}
	st := all.into(t, masking(t))
	refused(t, st, fork, filepath.Join(t.TempDir(), "sessions"), "masking changed the length of "+nameOf("10-00-00", thread), nameOf("11-00-00", fork))

	// Also when the masked file is on disk, from a restore of the parent.
	root := t.TempDir()
	res, err := restoreCodex(st, thread, root)
	must(t, err)
	if res.Notice == "" {
		t.Error("no notice")
	}
	refused(t, st, fork, root, "masking changed the length of "+nameOf("10-00-00", thread))

	// A second file of one thread refers to the first.
	second := nameOf("12-00-00", thread+"_"+fork)
	st = files{relOf(nameOf("10-00-00", thread)): parent, relOf(second): meta(thread, thread, "12-00-00", "/w", baseOf(thread, parent))}.into(t, masking(t))
	refused(t, st, thread, filepath.Join(t.TempDir(), "sessions"), "masking changed the length of "+nameOf("10-00-00", thread), second)

	// A mark as long as what it hides moves nothing, and what is masked in the
	// fork itself does not matter.
	const same, mark = "same-size-word-12345", "[REDACTED:pattern-2]"
	if len(mark) != len(same) {
		t.Fatal("the mark has another length")
	}
	parent = simple(thread, "10-00-00", 3) + unescaped(messages(3, 4, same))
	child = meta(fork, fork, "11-00-00", "/w", baseOf(thread, parent)) + unescaped(messages(5, 7, secret))
	st = files{relOf(nameOf("10-00-00", thread)): parent, relOf(nameOf("11-00-00", fork)): child}.into(t, masking(t))
	root = t.TempDir()
	res, err = restoreCodex(st, fork, root)
	must(t, err)
	if !strings.Contains(res.Notice, "3 lines") {
		t.Errorf("notice = %q", res.Notice)
	}
	wantTree(t, root, files{
		relOf(nameOf("10-00-00", thread)): strings.Replace(parent, same, mark, 1),
		relOf(nameOf("11-00-00", fork)):   strings.ReplaceAll(child, secret, "[REDACTED:api-key]"),
	})
}

// Codex counts in the file that is there. After a restore that is the masked one,
// and what goes on from it fits what is stored.
func TestCodexGoesOnFromARestoredMaskedFile(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
		r, errs := redact.New(nil)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		first, second, forked := nameOf("10-00-00", thread), nameOf("11-00-00", thread+"_"+child), nameOf("12-00-00", fork)
		st := files{relOf(first): meta(thread, thread, "10-00-00", "/w", "null") + unescaped(messages(1, 10, secret))}.into(t, redact.Wrap(linestore.Wrap(inner), r, nil))
		root := t.TempDir()
		_, err := restoreCodex(st, thread, root)
		must(t, err)
		masked := tree(t, root)[relOf(first)]
		if strings.Contains(masked, secret) {
			t.Fatal("nothing was masked")
		}

		// Turns are taken back from its middle, and it is forked at its end.
		kept := strings.Join(strings.SplitAfter(masked, "\n")[:6], "")
		added := files{
			relOf(second): meta(thread, thread, "11-00-00", "/w", baseOf(thread, kept)) + messages(7, 9, "after"),
			relOf(forked): meta(fork, fork, "12-00-00", "/w", baseOf(thread, masked)) + messages(11, 13, "fork"),
		}
		added.write(t, root)
		stats, err := backfill.RunCodex(ctx, &codex.Capture{Store: st, AccountID: account, Root: codex.Root(root)}, nil)
		must(t, err)
		if len(stats.Stopped) != 0 || stats.Files != 3 {
			t.Fatalf("backfill = %+v", stats)
		}
		for _, id := range []string{thread, fork} {
			before := tree(t, root)
			res, err := restoreCodex(st, id, root)
			must(t, err)
			if res.FilesWritten != 0 {
				t.Errorf("%s where its files are: %+v", id, res)
			}
			wantTree(t, root, before)
		}
		empty := t.TempDir()
		_, err = restoreCodex(st, thread, empty)
		must(t, err)
		wantTree(t, empty, files{relOf(first): masked, relOf(second): added[relOf(second)]})
		empty = t.TempDir()
		_, err = restoreCodex(st, fork, empty)
		must(t, err)
		wantTree(t, empty, tree(t, root))
	})
}

// A line that ends at the offset is the right one when its ordinal says so.
// Without an ordinal it is only that when masking moved nothing before it.
func TestCodexPlaceInAMaskedFile(t *testing.T) {
	first, forked := nameOf("10-00-00", thread), nameOf("11-00-00", fork)
	parent := simple(thread, "10-00-00", 3) + unescaped(messages(3, 4, secret)) + messages(4, 6, "plain")
	masked := strings.Replace(parent, secret, "[REDACTED:api-key]", 1)
	lines := func(text string, n int) string { return strings.Join(strings.SplitAfter(text, "\n")[:n], "") }
	bare := regexp.MustCompile(`"ordinal":\d+,`)
	at := func(ordinal, offset int) string {
		return fmt.Sprintf(`{"thread_id":%q,"end_ordinal_exclusive":%d,"end_byte_offset":%d}`, thread, ordinal, offset)
	}
	for _, c := range []struct {
		name, parent, base string
		ok                 bool
	}{
		{"before the masked line", parent, at(3, len(lines(parent, 3))), true},
		{"after it, in the masked file", parent, at(5, len(lines(masked, 5))), true},
		{"after it, in the file before masking", parent, at(5, len(lines(parent, 5))), false},
		{"after it, with another ordinal", parent, at(4, len(lines(masked, 5))), false},
		{"nothing of it", parent, at(0, 0), true},
		{"before it, without ordinals", bare.ReplaceAllString(parent, ""), at(3, len(bare.ReplaceAllString(lines(parent, 3), ""))), true},
		{"after it, without ordinals", bare.ReplaceAllString(parent, ""), at(5, len(bare.ReplaceAllString(lines(masked, 5), ""))), false},
		{"after it, without an ordinal in the base", parent, fmt.Sprintf(`{"thread_id":%q,"end_byte_offset":%d}`, thread, len(lines(masked, 5))), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := files{relOf(first): c.parent, relOf(forked): meta(fork, fork, "11-00-00", "/w", c.base)}.into(t, masking(t))
			root := filepath.Join(t.TempDir(), "sessions")
			if !c.ok {
				refused(t, st, fork, root, "masking changed the length of "+first, forked)
				return
			}
			_, err := restoreCodex(st, fork, root)
			must(t, err)
		})
	}
}

// The store has only the later files of a thread, as when the first one was
// compressed before the backfill.
func TestCodexEarlierFileNeverCaptured(t *testing.T) {
	first, second, third := nameOf("10-00-00", thread), nameOf("11-00-00", thread+"_"+child), nameOf("12-00-00", thread+"_"+fork)
	one := simple(thread, "10-00-00", 5)
	two := meta(thread, thread, "11-00-00", "/w", baseOf(thread, one)) + messages(6, 8, "two")
	end := strings.Replace(baseOf(thread, two), `"end_ordinal_exclusive":3`, `"end_ordinal_exclusive":8`, 1)
	three := meta(thread, thread, "12-00-00", "/w", end) + unescaped(messages(9, 11, secret))
	four := meta(fork, fork, "13-00-00", "/w", end)
	causes := []string{second, "an earlier file of its own thread", "never captured"}
	own := files{relOf(second): two}
	forked := files{relOf(second): two, relOf(nameOf("13-00-00", fork)): four}

	refused(t, own.store(t), thread, filepath.Join(t.TempDir(), "sessions"), causes...)
	refused(t, forked.store(t), fork, filepath.Join(t.TempDir(), "sessions"), causes...)
	// A later file is none that it can go on from, masked or not.
	refused(t, files{relOf(second): two, relOf(third): three}.into(t, masking(t)), thread, filepath.Join(t.TempDir(), "sessions"), causes...)
	// The second file is on disk, and in the store or not.
	root := t.TempDir()
	own.write(t, root)
	refused(t, forked.store(t), fork, root, causes...)
	refused(t, files{relOf(nameOf("13-00-00", fork)): four}.store(t), fork, root, causes...)

	// With the first one on disk, all is there; when it is too short, that is said.
	root = t.TempDir()
	disk := files{relOf(first) + ".zst": compressed(t, one)}
	disk.write(t, root)
	_, err := restoreCodex(own.store(t), thread, root)
	must(t, err)
	disk[relOf(second)] = two
	wantTree(t, root, disk)
	root = t.TempDir()
	files{relOf(first): simple(thread, "10-00-00", 4)}.write(t, root)
	refused(t, own.store(t), thread, root, second, "ends there")
}

// A subagent's thread is stored under its session. A fork of it needs that one.
func TestCodexForkOfASubagent(t *testing.T) {
	sub := meta(child, thread, "10-30-00", "/w", "null") + messages(1, 3, "sub")
	all := files{
		relOf(nameOf("10-00-00", thread)): simple(thread, "10-00-00", 3),
		relOf(nameOf("10-30-00", child)):  sub,
		relOf(nameOf("11-00-00", fork)):   meta(fork, fork, "11-00-00", "/w", baseOf(child, sub)) + messages(4, 6, "fork"),
	}
	st := all.store(t)
	root := t.TempDir()
	refused(t, st, fork, root, nameOf("11-00-00", fork), child, "a subagent of another session", "restore that session first")
	for _, id := range []string{thread, fork} {
		_, err := restoreCodex(st, id, root)
		must(t, err)
	}
	wantTree(t, root, all)
}

func TestCodexSessionsOfAnotherAccount(t *testing.T) {
	all, _, _, _ := forks()
	st := all.store(t)
	root := filepath.Join(t.TempDir(), "sessions")
	if _, err := restore.Session(ctx, st, "someone", restore.Args{SessionID: fork, CodexSessionsDir: root}, ""); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	// The ancestor is another account's.
	mine := linestore.Wrap(memsession.New())
	for rel, text := range all {
		who := account
		if strings.Contains(rel, thread) {
			who = "someone"
		}
		dir := t.TempDir()
		files{rel: text}.write(t, dir)
		_, err := backfill.RunCodex(ctx, &codex.Capture{Store: mine, AccountID: who, Root: codex.Root(dir)}, nil)
		must(t, err)
	}
	refused(t, mine, fork, root, "never captured")
}

// The options of Claude Code's restore say nothing about a Codex session.
func TestCodexTakesNoProjectFolder(t *testing.T) {
	st := files{relOf(nameOf("10-00-00", thread)): simple(thread, "10-00-00", 3)}.store(t)
	root := filepath.Join(t.TempDir(), "sessions")
	for _, args := range []restore.Args{{ProjectPath: "/x"}, {ProjectsDir: "/x"}} {
		args.SessionID, args.CodexSessionsDir = thread, root
		if _, err := restore.Session(ctx, st, account, args, ""); err == nil || !strings.Contains(err.Error(), "Claude Code") {
			t.Errorf("err = %v", err)
		}
	}
	wantTree(t, root, files{})
}

// A restored file is no news to the backfill, masked or not: nothing is stored
// again, no file is reported, and the session's record is as it was.
func TestCodexRestoredFilesAreKnown(t *testing.T) {
	first := nameOf("10-00-00", thread)
	text := meta(thread, thread, "10-00-00", "/private/folder", "null") + messages(1, 4, "the key "+secret)
	all := files{
		relOf(first):                               text,
		relOf(nameOf("10-30-00", child)):           meta(child, thread, "10-30-00", "/private/folder", "null") + messages(1, 3, secret),
		relOf(nameOf("11-00-00", thread+"_"+fork)): meta(thread, thread, "11-00-00", "/private/folder", "null") + messages(1, 3, "two"),
	}
	for name, st := range map[string]session.Store{"as written": linestore.Wrap(memsession.New()), "masked": masking(t)} {
		t.Run(name, func(t *testing.T) {
			all.into(t, st)
			root := t.TempDir()
			_, err := restoreCodex(st, thread, root)
			must(t, err)
			before, err := st.FullSession(ctx, account, thread)
			must(t, err)
			spy := &counting{Store: st}
			run := func() backfill.CodexStats {
				stats, err := backfill.RunCodex(ctx, &codex.Capture{Store: spy, AccountID: account, Root: codex.Root(root)}, nil)
				must(t, err)
				return stats
			}
			if stats := run(); len(stats.Stopped) != 0 || stats.Lines != 0 || stats.SubagentLines != 0 || stats.Files != 3 || spy.n != 0 {
				t.Errorf("stats = %+v, %d writes", stats, spy.n)
			}
			after, err := st.FullSession(ctx, account, thread)
			must(t, err)
			if fmt.Sprint(before) != fmt.Sprint(after) {
				t.Errorf("the session changed:\n%v\n%v", before, after)
			}

			// Codex goes on with the session: the new lines go behind the others.
			path := filepath.Join(root, relOf(nameOf("11-00-00", thread+"_"+fork)))
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			must(t, err)
			_, err = f.WriteString(messages(3, 5, "resumed"))
			must(t, errors.Join(err, f.Close()))
			if stats := run(); len(stats.Stopped) != 0 || stats.Lines != 2 {
				t.Errorf("after a resume: %+v", stats)
			}
			if n, err := st.CountTranscriptLines(ctx, account, thread); err != nil || n != 4+3+2 {
				t.Errorf("%d lines, %v", n, err)
			}
			root = t.TempDir()
			_, err = restoreCodex(st, thread, root)
			must(t, err)
		})
	}
}

// counting counts the writes of a capture.
type counting struct {
	session.Store
	n int
}

func (c *counting) UpsertSession(ctx context.Context, s session.Session) error {
	c.n++
	return c.Store.UpsertSession(ctx, s)
}

func (c *counting) TouchSession(ctx context.Context, account, id string, at time.Time) error {
	c.n++
	return c.Store.TouchSession(ctx, account, id, at)
}

func (c *counting) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	c.n++
	return c.Store.UpsertTranscriptLines(ctx, lines)
}

func (c *counting) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	c.n++
	return c.Store.UpsertSubagentLines(ctx, lines)
}
