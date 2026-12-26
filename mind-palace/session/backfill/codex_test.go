package backfill_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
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
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex/codextest"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/livestate"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const (
	thread = "01a2b000-0000-7000-8000-000000000001"
	child  = "01a2b000-0000-7000-8000-000000000002"
	other  = "01a2b000-0000-7000-8000-000000000003"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// runCodex is one run of the backfill, as a process of its own.
func runCodex(t testing.TB, st session.Store, root string, change ...func(*codex.Capture)) (backfill.CodexStats, string) {
	t.Helper()
	c := &codex.Capture{Store: st, AccountID: "acc", Root: codex.Root(root)}
	for _, f := range change {
		f(c)
	}
	var logs bytes.Buffer
	stats, err := backfill.RunCodex(context.Background(), c, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	must(t, err)
	return stats, logs.String()
}

// excluding is a capture with excludePaths, as the daemon has them.
func excluding(patterns ...string) func(*codex.Capture) {
	return func(c *codex.Capture) { c.Excluded = redact.ExcludedFolder(patterns) }
}

func write(t testing.TB, root, rel, text string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

func rolloutName(at, id string) string { return "rollout-2026-12-20T" + at + "-" + id + ".jsonl" }

// rollout is the text of a file: its session_meta, a turn_context with the
// model and n lines. root is the thread at the root, or the thread itself.
func rollout(id, root, at, cwd, model string, n int) string {
	at = "2026-12-20T" + strings.ReplaceAll(at, "-", ":") + "Z"
	return fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"session_id":%q,"timestamp":%q,"cwd":%q}}`+"\n", at, id, root, at, cwd) +
		turn(at, cwd, model) + messages(at, id+at, n)
}

func turn(at, cwd, model string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"turn_context","payload":{"cwd":%q,"model":%q}}`+"\n", at, cwd, model)
}

func messages(at, tag string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `{"timestamp":%q,"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"%s line %d"}]}}`+"\n", at, tag, i)
	}
	return b.String()
}

// originals is the texts of a transcript or a subagent, by seq.
func originals(t testing.TB, st session.Store, account, id, subagent string) map[int]string {
	t.Helper()
	out := map[int]string{}
	for from := 0; ; {
		page, err := st.OriginalLines(context.Background(), session.OriginalQuery{AccountID: account, SessionID: id, SubagentID: subagent, FromSeq: from})
		must(t, err)
		if len(page) == 0 {
			return out
		}
		for _, l := range page {
			out[l.Seq], from = l.Original, l.Seq+1
		}
	}
}

// holds fails unless the store has these texts in this order, from seq 0.
func holds(t testing.TB, st session.Store, id, subagent string, texts ...string) {
	t.Helper()
	want := map[int]string{}
	if all := strings.Join(texts, ""); all != "" {
		for i, line := range strings.Split(strings.TrimSuffix(all, "\n"), "\n") {
			want[i] = line
		}
	}
	if got := originals(t, st, "acc", id, subagent); !maps.Equal(got, want) {
		t.Errorf("%s %s: %d lines are stored, want %d, as written", id, subagent, len(got), len(want))
	}
}

func getSession(t testing.TB, st session.Store, id string) session.Doc {
	t.Helper()
	d, err := st.GetSession(context.Background(), "acc", id)
	must(t, err)
	return d
}

// hookEvents are the names of the session's events.
func hookEvents(t testing.TB, st session.Store, id string) []string {
	t.Helper()
	full, err := st.FullSession(context.Background(), "acc", id)
	must(t, err)
	var out []string
	for _, ev := range full.Docs("hook_events") {
		name, _ := ev.String("hook_event_name")
		out = append(out, name)
	}
	return out
}

// writes counts the calls that write, and lets left of them through when
// limited.
type writes struct {
	session.Store
	n, left int
	limited bool
}

var errDown = errors.New("the store is down")

func (w *writes) write() error {
	w.n++
	if w.limited && w.n > w.left {
		return errDown
	}
	return nil
}

func (w *writes) UpsertSession(ctx context.Context, s session.Session) error {
	if err := w.write(); err != nil {
		return err
	}
	return w.Store.UpsertSession(ctx, s)
}

func (w *writes) TouchSession(ctx context.Context, account, id string, at time.Time) error {
	if err := w.write(); err != nil {
		return err
	}
	return w.Store.TouchSession(ctx, account, id, at)
}

func (w *writes) SetModel(ctx context.Context, account, id, model string, at time.Time) (string, bool, error) {
	if err := w.write(); err != nil {
		return "", false, err
	}
	return w.Store.SetModel(ctx, account, id, model, at)
}

func (w *writes) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	if err := w.write(); err != nil {
		return err
	}
	return w.Store.UpsertTranscriptLines(ctx, lines)
}

func (w *writes) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	if err := w.write(); err != nil {
		return err
	}
	return w.Store.UpsertSubagentLines(ctx, lines)
}

// recordings puts every recorded rollout into a Codex folder and gives the
// texts by session and subagent, in the order of the files.
func recordings(t *testing.T) (root string, files int, texts map[[2]string]string) {
	t.Helper()
	root, texts = t.TempDir(), map[[2]string]string{}
	from := filepath.Join("..", "agents", "codex", "testdata", "rollouts")
	names := map[string]string{}
	must(t, filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		// These two hold the same files as a-plain and b-shell, at another time.
		if err == nil && !d.IsDir() && !strings.Contains(path, "f-resume") && names[d.Name()] == "" {
			names[d.Name()] = path
		}
		return err
	}))
	for _, name := range slices.Sorted(maps.Keys(names)) {
		raw, err := os.ReadFile(names[name])
		must(t, err)
		write(t, root, strings.ReplaceAll(name[8:18], "-", "/")+"/"+name, string(raw))
		id, _ := codex.ThreadOf(name)
		key := [2]string{id, ""}
		if id == "01a29e9a-399d-74a1-ac0c-986c28ea9345" {
			key = [2]string{"01a29e9a-2fda-7690-8e3c-979d499c38ee", id}
		}
		texts[key] += string(raw)
	}
	return root, len(names), texts
}

// Every line of every recording is stored once, as Codex wrote it: a subagent's
// under its root session, a second file after the first. It is history: no
// event is published, and no session is live, hot or has a limits sample,
// though the files were written just now.
func TestCodexStoresEveryLineOnce(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
		root, files, texts := recordings(t)
		published := &recorder{}
		st := &writes{Store: linestore.Wrap(sessionevents.Wrap(inner, published, sessionevents.Options{}))}
		want := backfill.CodexStats{Files: files, Stopped: []daemonsock.CodexStopped{}}
		for key, text := range texts {
			if n := strings.Count(text, "\n"); key[1] == "" {
				want.Sessions++
				want.Lines += n
			} else {
				want.SubagentLines += n
			}
		}
		stats, logs := runCodex(t, st, root)
		if !reflect.DeepEqual(stats, want) || logs != "" {
			t.Errorf("stats = %+v, want %+v; logs %q", stats, want, logs)
		}
		check := func() {
			t.Helper()
			for key, text := range texts {
				holds(t, st, key[0], key[1], text)
				d := getSession(t, st, key[0])
				seen, _ := d["last_seen"].(time.Time)
				if agent, _ := d.String("agent"); agent != session.AgentCodex || d["live_state"] != nil || seen.IsZero() || time.Since(seen) < 0 {
					t.Errorf("session %s = %v", key[0], d)
				}
				if h := livestate.Hotness(seen, time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)); h != livestate.Cold {
					t.Errorf("session %s is %s, last seen %s", key[0], h, seen)
				}
				if events := hookEvents(t, st, key[0]); !slices.Equal(events, []string{session.ModelChangedEventName}) {
					t.Errorf("session %s has the events %v, want one of its model", key[0], events)
				}
			}
		}
		check()

		st.n = 0
		want.Lines, want.SubagentLines = 0, 0
		if stats, _ := runCodex(t, st, root); !reflect.DeepEqual(stats, want) || st.n != 0 {
			t.Errorf("the second run: stats = %+v, %d writes; want %+v and none", stats, st.n, want)
		}
		check()
		must(t, st.Close(context.Background()))
		if len(published.got) != 0 {
			t.Errorf("it published %v", published.got)
		}
	})
}

// The time in the name decides, not the folder or the time of the file.
func TestCodexTakesFilesInTheOrderOfTheirNames(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	one, two := rollout(thread, thread, "10-00-00", "/w", "m", 3), rollout(thread, thread, "11-00-00", "/w", "m", 2)
	sub := rollout(child, thread, "10-30-00", "/w", "m", 1)
	write(t, root, "2026/12/21/"+rolloutName("10-00-00", thread), one)
	write(t, root, "2026/12/20/"+rolloutName("10-30-00", child), sub)
	write(t, root, "2026/12/19/"+rolloutName("11-00-00", thread+"_"+other), two)
	var order []string
	spy := &batches{Store: st, order: &order}
	stats, logs := runCodex(t, spy, root)
	if stats.Files != 3 || stats.Sessions != 1 || stats.Lines != 9 || stats.SubagentLines != 3 || len(stats.Stopped) != 0 || logs != "" {
		t.Errorf("stats = %+v, logs %q", stats, logs)
	}
	if want := []string{"transcript 0", "transcript 1", "subagent 0", "subagent 1", "transcript 5", "transcript 6"}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	holds(t, st, thread, "", one, two)
	holds(t, st, thread, child, sub)
}

// goes is a store that calls next before each session is read.
type goes struct {
	session.Store
	next func(id string)
}

func (g goes) GetSession(ctx context.Context, account, id string) (session.Doc, error) {
	g.next(id)
	return g.Store.GetSession(ctx, account, id)
}

// A file that was gone when its turn came, and is back, still has its place before
// the next one of its thread.
func TestCodexAFileThatIsAwayForAMoment(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	one, two := rollout(thread, thread, "10-00-00", "/w", "m", 3), rollout(thread, thread, "11-00-00", "/w", "m", 2)
	write(t, root, "2026/12/19/"+rolloutName("09-00-00", other), rollout(other, other, "09-00-00", "/w", "m", 1))
	write(t, root, "2026/12/20/"+rolloutName("10-00-00", thread), one)
	write(t, root, "2026/12/21/"+rolloutName("11-00-00", thread+"_"+other), two)
	day := filepath.Join(root, "2026", "12", "20")
	runCodex(t, goes{st, func(id string) {
		if id == other {
			_ = os.Rename(day, day+".away")
		} else {
			_ = os.Rename(day+".away", day)
		}
	}}, root)
	holds(t, st, thread, "", one, two)
}

// batches notes the first line of each batch.
type batches struct {
	session.Store
	order *[]string
}

func (b *batches) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	*b.order = append(*b.order, fmt.Sprint("transcript ", lines[0].Seq))
	return b.Store.UpsertTranscriptLines(ctx, lines)
}

func (b *batches) UpsertSubagentLines(ctx context.Context, lines []session.SubagentLine) error {
	*b.order = append(*b.order, fmt.Sprint("subagent ", lines[0].Seq))
	return b.Store.UpsertSubagentLines(ctx, lines)
}

// A file that cannot be stored is named with the reason, and what is stored of
// it stays. The others go on.
func TestCodexNamesTheFilesItDoesNotStore(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	day := "2026/12/20/"
	one, short := rollout(thread, thread, "10-00-00", "/w", "m", 3), rollout(other, other, "10-00-01", "/w", "m", 3)
	first := write(t, root, day+rolloutName("10-00-00", thread), one)
	shorter := write(t, root, day+rolloutName("10-00-01", other), short)
	runCodex(t, st, root)

	must(t, os.WriteFile(first, []byte(strings.Replace(one, `"cwd":"/w"`, `"cwd":"/w","history_mode":"paginated"`, 1)), 0o600))
	must(t, os.WriteFile(shorter, []byte(short[:strings.LastIndex(strings.TrimSpace(short), "\n")+1]), 0o600))
	const noRollout, unfinished, good = "01a2b000-0000-7000-8000-000000000004", "01a2b000-0000-7000-8000-000000000005", "01a2b000-0000-7000-8000-000000000006"
	after := write(t, root, day+rolloutName("11-00-00", thread+"_"+child), rollout(thread, thread, "11-00-00", "/w", "m", 1))
	odd := write(t, root, day+rolloutName("12-00-00", noRollout), messages("2026-12-20T12:00:00Z", "SECRET", 1))
	unnamed := write(t, root, day+rolloutName("12-00-01", noRollout), rollout(child, child, "12-00-01", "/w", "m", 1))
	twin := write(t, root, "2026/12/21/"+rolloutName("10-00-01", other), short)
	write(t, root, day+rolloutName("12-00-02", unfinished), `{"type":"session_meta"`)
	write(t, root, day+rolloutName("12-00-03", good), rollout(good, good, "12-00-03", "/w", "m", 1))
	write(t, root, day+rolloutName("09-00-00", good)+".zst", "not lines\nat all\n")
	write(t, root, "2025/01/01/"+rolloutName("09-00-01", good)+".zst", "")
	write(t, root, day+"notes.jsonl.zst", "")

	stats, logs := runCodex(t, st, root)
	rel := func(path string) string {
		out, err := filepath.Rel(root, path)
		must(t, err)
		return out
	}
	want := backfill.CodexStats{Files: 8, Sessions: 4, Lines: 3, Unfinished: 1, Compressed: 2, Stopped: []daemonsock.CodexStopped{
		{SessionID: thread, ThreadID: thread, File: rel(first), Reason: codex.Rewritten},
		{SessionID: other, ThreadID: other, File: rel(shorter), Reason: codex.Shorter},
		{SessionID: other, ThreadID: other, File: rel(twin), Reason: codex.Copied},
		{SessionID: thread, ThreadID: thread, File: rel(after), Reason: codex.PreviousFile},
		{ThreadID: noRollout, File: rel(odd), Reason: codex.NotARollout},
		{SessionID: child, ThreadID: child, File: rel(unnamed), Reason: codex.UnknownName},
	}}
	if !reflect.DeepEqual(stats, want) {
		t.Errorf("stats =\n%+v, want\n%+v", stats, want)
	}
	if strings.Contains(logs, "SECRET") {
		t.Errorf("the log has content: %s", logs)
	}
	holds(t, st, thread, "", one)
	holds(t, st, other, "", short)
	holds(t, st, child, "")
}

// An excluded folder and another account's session leave the whole session
// out, counted once, with one warning.
func TestCodexLeavesSessionsOut(t *testing.T) {
	const sibling = "01a2b000-0000-7000-8000-000000000004"
	fill := func(t *testing.T) string {
		root := t.TempDir()
		write(t, root, rolloutName("10-00-00", thread), rollout(thread, thread, "10-00-00", "/work", "m", 2))
		write(t, root, rolloutName("10-00-01", child), rollout(child, thread, "10-00-01", "/work", "m", 1))
		write(t, root, rolloutName("10-00-02", sibling), rollout(sibling, thread, "10-00-02", "/work", "m", 1)+turn("2026-12-20T10:00:03Z", "/secret/x", "m"))
		write(t, root, rolloutName("10-00-03", other), rollout(other, other, "10-00-03", "/work", "m", 1))
		return root
	}
	check := func(t *testing.T, st session.Store, stats backfill.CodexStats, logs string) {
		t.Helper()
		if want := (backfill.CodexStats{Files: 4, Sessions: 1, Lines: 3, LeftOut: 1, Stopped: []daemonsock.CodexStopped{}}); !reflect.DeepEqual(stats, want) {
			t.Errorf("stats = %+v, want %+v", stats, want)
		}
		if strings.Count(logs, "\n") != 1 || !strings.Contains(logs, "left out") || !strings.Contains(logs, thread) || strings.Contains(logs, "acc-1") {
			t.Errorf("log = %q, want one line that names the session", logs)
		}
		if _, err := st.GetSession(context.Background(), "acc", thread); !errors.Is(err, session.ErrNotFound) {
			t.Errorf("the session: %v", err)
		}
		holds(t, st, thread, "")
		holds(t, st, thread, child)
	}
	t.Run("excluded", func(t *testing.T) {
		st := linestore.Wrap(memsession.New())
		stats, logs := runCodex(t, st, fill(t), excluding("/secret"))
		check(t, st, stats, logs)
	})
	t.Run("another account", func(t *testing.T) {
		sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
			st := linestore.Wrap(inner)
			must(t, st.UpsertSession(context.Background(), session.Session{SessionID: thread, AccountID: "acc-1", LastSeen: time.Now()}))
			stats, logs := runCodex(t, st, fill(t))
			check(t, st, stats, logs)
		})
	})
}

func TestCodexLeavesOutEachWayToNameAnExcludedFolder(t *testing.T) {
	for name, secret := range codextest.SecretLines {
		root, st := t.TempDir(), linestore.Wrap(memsession.New())
		write(t, root, rolloutName("10-00-00", thread), rollout(thread, thread, "10-00-00", "/w", "m", 1))
		write(t, root, rolloutName("10-00-01", child), rollout(child, thread, "10-00-01", "/w", "m", 1)+secret)
		if stats, _ := runCodex(t, st, root, excluding("/secret")); stats.LeftOut != 1 || stats.Lines+stats.SubagentLines != 0 {
			t.Errorf("%s: stats = %+v", name, stats)
		}
		holds(t, st, thread, "")
		holds(t, st, thread, child)
	}
}

// What is stored under "unknown" follows the login, as with Claude Code.
func TestCodexFollowsTheLoginInAOnePersonStore(t *testing.T) {
	sessiontest.EachRestampStore(t, func(t *testing.T, inner session.Store) {
		root, st := t.TempDir(), linestore.Wrap(inner)
		one, two := rollout(thread, thread, "10-00-00", "/w", "m", 3), rollout(thread, thread, "11-00-00", "/w", "m", 2)
		write(t, root, rolloutName("10-00-00", thread), one)
		write(t, root, rolloutName("11-00-00", thread+"_"+other), two)
		runCodex(t, st, root, func(c *codex.Capture) { c.AccountID = "unknown" })
		if stats, logs := runCodex(t, st, root); stats.Lines != 9 || stats.LeftOut != 0 || logs != "" {
			t.Errorf("stats = %+v, logs %q", stats, logs)
		}
		holds(t, st, thread, "", one, two)
	})
}

func TestCodexCountsALineTooLargeToStore(t *testing.T) {
	root, inner := t.TempDir(), memsession.New()
	text := rollout(thread, thread, "10-00-00", "/w", "m", 1)
	big := messages("2026-12-20T10:00:00Z", strings.Repeat("x", 5000), 1)
	write(t, root, rolloutName("10-00-00", thread), text+big+messages("2026-12-20T10:00:00Z", "after", 1))
	write(t, root, rolloutName("10-00-01", child), rollout(child, thread, "10-00-01", "/w", "m", 0)+big)
	stats, _ := runCodex(t, linestore.Wrap(sessiontest.WithLineLimit(inner, 4096)), root)
	if want := (backfill.CodexStats{Files: 2, Sessions: 1, Lines: 4, SubagentLines: 2, TooLarge: 2, Stopped: []daemonsock.CodexStopped{}}); !reflect.DeepEqual(stats, want) {
		t.Errorf("stats = %+v, want %+v", stats, want)
	}
	if got := slices.Sorted(maps.Keys(originals(t, inner, "acc", thread, ""))); !slices.Equal(got, []int{0, 1, 2, 4}) {
		t.Errorf("stored lines %v, want all but 3", got)
	}
}

// refusing fails the writes of one session.
type refusing struct {
	session.Store
	id string
}

func (s refusing) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	if lines[0].SessionID == s.id {
		return errDown
	}
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

// A store that refuses a session is reported, the others are stored, and the
// next run stores the rest.
func TestCodexGoesOnAfterAStoreError(t *testing.T) {
	root, st := t.TempDir(), linestore.Wrap(memsession.New())
	one, two := rollout(thread, thread, "10-00-00", "/w", "m", 2), rollout(other, other, "10-00-01", "/w", "m", 2)
	name := rolloutName("10-00-00", thread)
	write(t, root, name, one)
	write(t, root, rolloutName("10-00-01", other), two)
	stats, logs := runCodex(t, refusing{st, thread}, root)
	if want := (backfill.CodexStats{Files: 2, Sessions: 2, Lines: 4, Stopped: []daemonsock.CodexStopped{
		{SessionID: thread, ThreadID: thread, File: name, Reason: codex.StoreError}}}); !reflect.DeepEqual(stats, want) {
		t.Errorf("stats = %+v, want %+v", stats, want)
	}
	if !strings.Contains(logs, name) || !strings.Contains(logs, errDown.Error()) {
		t.Errorf("log = %q", logs)
	}
	holds(t, st, other, "", two)
	if stats, _ := runCodex(t, st, root); stats.Lines != 4 || len(stats.Stopped) != 0 {
		t.Errorf("the next run: %+v", stats)
	}
	holds(t, st, thread, "", one)
}

// A run that ends at any write leaves what the next one needs: the result is
// that of one run.
func TestCodexGoesOnAfterAnInterruptedRun(t *testing.T) {
	root := t.TempDir()
	one := rollout(thread, thread, "10-00-00", "/w", "m-a", 510) + turn("2026-12-20T10:10:00Z", "/w", "m-b") + messages("2026-12-20T10:10:00Z", "more", 2)
	sub, two := rollout(child, thread, "10-30-00", "/w", "m-c", 2), rollout(thread, thread, "11-00-00", "/w", "m-d", 2)
	write(t, root, rolloutName("10-00-00", thread), one)
	write(t, root, rolloutName("10-30-00", child), sub)
	write(t, root, rolloutName("11-00-00", thread+"_"+other), two)
	for n := 0; ; n++ {
		st := linestore.Wrap(memsession.New())
		first := &writes{Store: st, limited: true, left: n}
		runCodex(t, first, root)
		stats, logs := runCodex(t, st, root)
		if len(stats.Stopped) != 0 || logs != "" {
			t.Fatalf("after write %d: %+v, logs %q", n, stats, logs)
		}
		holds(t, st, thread, "", one, two)
		holds(t, st, thread, child, sub)
		d := getSession(t, st, thread)
		if model, _ := d.String("model"); model != "m-d" {
			t.Errorf("after write %d the model is %q", n, model)
		}
		if at, _ := d["last_seen"].(time.Time); !at.Equal(time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)) {
			t.Errorf("after write %d it was last seen %v", n, at)
		}
		if files := codex.RecordedFiles(d); len(files) != 3 || files[2].FirstSeq != 515 {
			t.Errorf("after write %d the files are %+v", n, files)
		}
		if first.n <= n {
			if n < 10 {
				t.Errorf("only %d writes", n)
			}
			return
		}
	}
}

// The model of a session comes from its lines, each switch once. One that a
// hook has set stays, unless later lines name another.
func TestCodexRecordsTheModel(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	text := rollout(thread, thread, "10-00-00", "/w", "m-a", 1) + turn("2026-12-20T10:10:00Z", "/w", "m-b")
	for _, c := range []struct {
		name, known, model string
		events             int
	}{
		{"not known", "", "m-b", 2},
		{"known", "m-b", "m-b", 0},
		{"another", "m-x", "m-b", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, st := t.TempDir(), linestore.Wrap(memsession.New())
			path := write(t, root, rolloutName("10-00-00", thread), text)
			must(t, st.UpsertSession(ctx, session.Session{SessionID: thread, AccountID: "acc", Agent: session.AgentCodex, LastSeen: at}))
			_, _, err := st.SetModel(ctx, "acc", thread, c.known, at)
			must(t, err)
			for range 2 {
				runCodex(t, st, root)
				d := getSession(t, st, thread)
				if model, _ := d.String("model"); model != c.model || len(hookEvents(t, st, thread)) != c.events {
					t.Errorf("model %q with the events %v, want %q with %d", model, hookEvents(t, st, thread), c.model, c.events)
				}
				if when, _ := d["model_changed_at"].(time.Time); when.After(at.Add(time.Hour)) {
					t.Errorf("the model changed at %v", when)
				}
			}
			// The user has changed the model since, and nothing new is in the file.
			_, _, err = st.SetModel(ctx, "acc", thread, "m-new", at.Add(15*time.Minute))
			must(t, err)
			runCodex(t, st, root)
			if model, _ := getSession(t, st, thread).String("model"); model != "m-new" {
				t.Errorf("a run without new lines set the model to %q", model)
			}
			must(t, os.WriteFile(path, []byte(text+turn("2026-12-20T10:20:00Z", "/w", "m-c")), 0o600))
			runCodex(t, st, root)
			if model, _ := getSession(t, st, thread).String("model"); model != "m-c" {
				t.Errorf("new lines left the model at %q", model)
			}
		})
	}
}

// usage is a usage record of a thread, which names the model that answered.
func usage(at, id, model string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"thread_id":%q,"model":%q,"usage":{"input_tokens":1}}}`+"\n", at, id, model)
}

// A usage record names the model too, and it can be another one than that of
// the turn_context. A second run comes to the same model as the first one.
func TestCodexFindsTheSameModelInASecondRun(t *testing.T) {
	const start = "2026-12-20T10:00:0"
	head := rollout(thread, thread, "10-00-00", "/w", "gpt-6", 0)
	for name, text := range map[string]string{
		"another model answers": head + usage(start+"1Z", thread, "gpt-6") + usage(start+"2Z", thread, "gpt-6-mini") +
			usage(start+"3Z", thread, "gpt-6-mini") + messages(start+"4Z", "end", 1),
		"the usage of the parent of a fork": head + turn(start+"2Z", "/w", "gpt-6-mini") + usage(start+"3Z", other, "gpt-5") +
			messages(start+"4Z", "end", 1),
	} {
		t.Run(name, func(t *testing.T) {
			sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
				root, st := t.TempDir(), linestore.Wrap(inner)
				write(t, root, rolloutName("10-00-00", thread), text)
				for run := 1; run <= 3; run++ {
					runCodex(t, st, root)
					d := getSession(t, st, thread)
					model, _ := d.String("model")
					at, _ := d["model_changed_at"].(time.Time)
					if events := hookEvents(t, st, thread); model != "gpt-6-mini" || len(events) != 2 || !at.Equal(time.Date(2026, 12, 20, 10, 0, 2, 0, time.UTC)) {
						t.Errorf("run %d: model %q since %v with the events %v, want gpt-6-mini since 10:00:02 with 2", run, model, at, events)
					}
				}
			})
		})
	}
}

// After a run that was cut off, the model has the time of the line that first
// names it, as after a whole run, and not that of the last line.
func TestCodexDatesTheModelByItsLineAfterAnInterruptedRun(t *testing.T) {
	const start = "2026-12-20T10:00:0"
	root := t.TempDir()
	write(t, root, rolloutName("10-00-00", thread), rollout(thread, thread, "10-00-00", "/w", "m-a", 1)+
		turn(start+"3Z", "/w", "m-b")+usage(start+"5Z", thread, "m-b")+messages(start+"9Z", "end", 1))
	for n := 0; ; n++ {
		st := linestore.Wrap(memsession.New())
		first := &writes{Store: st, limited: true, left: n}
		runCodex(t, first, root)
		runCodex(t, st, root)
		d := getSession(t, st, thread)
		model, _ := d.String("model")
		if at, _ := d["model_changed_at"].(time.Time); model != "m-b" || !at.Equal(time.Date(2026, 12, 20, 10, 0, 3, 0, time.UTC)) {
			t.Errorf("after write %d the model is %q since %v, want m-b since 10:00:03", n, model, at)
		}
		if first.n <= n {
			return
		}
	}
}

// silent is a store that answers nothing after some reads of a session, each
// of which begins a file.
type silent struct {
	session.Store
	reads, left int
}

func (s *silent) GetSession(ctx context.Context, account, id string) (session.Doc, error) {
	if s.reads++; s.reads > s.left {
		return nil, errDown
	}
	return s.Store.GetSession(ctx, account, id)
}

// manyFiles is a folder with the files of n sessions.
func manyFiles(t *testing.T, n int) (root string, ids []string) {
	t.Helper()
	root = t.TempDir()
	for i := range n {
		id := fmt.Sprintf("01a2b000-0000-7000-8000-0000000001%02d", i)
		at := fmt.Sprintf("10-00-%02d", i)
		write(t, root, rolloutName(at, id), rollout(id, id, at, "/w", "m", 1))
		ids = append(ids, id)
	}
	return root, ids
}

// Each request to a store that does not answer takes its whole timeout, so the
// run does not go through all files. It says how many are left, and the next
// run stores them.
func TestCodexStopsWhenTheStoreDoesNotAnswer(t *testing.T) {
	root, _ := manyFiles(t, 40)
	st := linestore.Wrap(memsession.New())
	down := &silent{Store: st, left: 10}
	stats, logs := runCodex(t, down, root)
	if tried := len(stats.Stopped); stats.Files != 40 || tried != 5 || stats.NotTried == 0 || stats.Lines == 0 || stats.Lines != 3*(40-tried-stats.NotTried) {
		t.Errorf("stats = %+v", stats)
	}
	if n := down.reads - down.left; n != 6 {
		t.Errorf("%d requests were sent to a store that does not answer, want one for each of 5 files and one to ask", n)
	}
	if strings.Count(logs, "\n") != 6 || strings.Count(logs, "does not answer") != 1 {
		t.Errorf("logs = %s", logs)
	}
	if next, logs := runCodex(t, st, root); next.Files != 40 || next.NotTried != 0 || next.Lines != 3*40-stats.Lines || logs != "" {
		t.Errorf("the next run: %+v, logs %q", next, logs)
	}
}

// Files that a store refuses, though it answers, do not keep the others out,
// however many come after each other: the next run would stop there as well.
func TestCodexGoesOnWhenTheStoreRefusesManyFiles(t *testing.T) {
	root, ids := manyFiles(t, 14)
	var st session.Store = linestore.Wrap(memsession.New())
	for _, id := range ids[:12] {
		st = refusing{st, id}
	}
	if stats, _ := runCodex(t, st, root); stats.Files != 14 || len(stats.Stopped) != 12 || stats.NotTried != 0 || stats.Lines != 6 {
		t.Errorf("stats = %+v", stats)
	}
}

// racing calls a function before one of its writes or reads, once.
type racing struct {
	session.Store
	afterUpsert, beforeOriginals func()
}

func once(f *func()) {
	if g := *f; g != nil {
		*f = nil
		g()
	}
}

func (r *racing) UpsertSession(ctx context.Context, s session.Session) error {
	err := r.Store.UpsertSession(ctx, s)
	once(&r.afterUpsert)
	return err
}

func (r *racing) OriginalLines(ctx context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	once(&r.beforeOriginals)
	return r.Store.OriginalLines(ctx, q)
}

// The daemon can store the same session at the same moment: a list of files
// that it wrote over the backfill's, or a line that came since, is no failure.
func TestCodexTriesAgainWhenTheDaemonWasFaster(t *testing.T) {
	ctx := context.Background()
	t.Run("another list of files", func(t *testing.T) {
		root, st := t.TempDir(), linestore.Wrap(memsession.New())
		text := rollout(thread, thread, "10-00-00", "/w", "m", 2)
		write(t, root, rolloutName("10-00-00", thread), text)
		theirs := session.RolloutFile{ThreadID: child, Name: rolloutName("10-00-01", child), Head: strings.Repeat("a", 64)}
		stats, logs := runCodex(t, &racing{Store: st, afterUpsert: func() {
			must(t, st.UpsertSession(ctx, session.Session{SessionID: thread, AccountID: "acc", RolloutFiles: []session.RolloutFile{theirs}}))
		}}, root)
		if len(stats.Stopped) != 0 || stats.LeftOut != 0 || logs != "" {
			t.Errorf("stats = %+v, logs %q", stats, logs)
		}
		holds(t, st, thread, "", text)
		if files := codex.RecordedFiles(getSession(t, st, thread)); len(files) != 2 {
			t.Errorf("files = %+v", files)
		}
	})
	t.Run("more lines", func(t *testing.T) {
		root, st := t.TempDir(), linestore.Wrap(memsession.New())
		text := rollout(thread, thread, "10-00-00", "/w", "m", 2)
		path := write(t, root, rolloutName("10-00-00", thread), text)
		runCodex(t, st, root)
		more := text + messages("2026-12-20T10:00:09Z", "more", 2)
		stats, logs := runCodex(t, &racing{Store: st, beforeOriginals: func() {
			must(t, os.WriteFile(path, []byte(more), 0o600))
			runCodex(t, st, root)
		}}, root)
		if len(stats.Stopped) != 0 || logs != "" {
			t.Errorf("stats = %+v, logs %q", stats, logs)
		}
		holds(t, st, thread, "", more)
	})
}

// The folder is listed once, but a session's other files are looked at as they
// are when a file of it is stored.
func TestCodexSeesAFolderThatIsNamedDuringTheRun(t *testing.T) {
	second := rolloutName("11-00-00", thread+"_"+other)
	one, two := rollout(thread, thread, "10-00-00", "/w", "m", 2), rollout(thread, thread, "11-00-00", "/w", "m", 2)
	sub := rollout(child, thread, "12-00-00", "/w", "m", 1)
	for name, change := range map[string]func(t *testing.T, root string){
		"in a file that was there": func(t *testing.T, root string) {
			write(t, root, rolloutName("12-00-00", child), sub+turn("2026-12-20T12:00:03Z", "/secret", "m"))
		},
		"in a new file, with later lines": func(t *testing.T, root string) {
			write(t, root, rolloutName("12-00-01", other), rollout(other, thread, "12-00-01", "/secret", "m", 1))
			write(t, root, second, two+messages("2026-12-20T12:00:09Z", "more", 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, st := t.TempDir(), linestore.Wrap(memsession.New())
			write(t, root, rolloutName("10-00-00", thread), one)
			write(t, root, second, two)
			write(t, root, rolloutName("12-00-00", child), sub)
			runCodex(t, &racing{Store: st, afterUpsert: func() { change(t, root) }}, root, excluding("/secret"))
			holds(t, st, thread, "", one)
			holds(t, st, thread, child)
		})
	}
}

func TestCodexWithoutAFolder(t *testing.T) {
	stats, logs := runCodex(t, memsession.New(), filepath.Join(t.TempDir(), "none"))
	if !reflect.DeepEqual(stats, backfill.CodexStats{Stopped: []daemonsock.CodexStopped{}}) || logs != "" {
		t.Errorf("stats = %+v, logs %q", stats, logs)
	}
	file := write(t, t.TempDir(), "sessions/x", "")
	if _, err := backfill.RunCodex(context.Background(), &codex.Capture{Store: memsession.New(), Root: codex.Root(filepath.Join(file, "sessions"))}, nil); err == nil {
		t.Error("a folder that cannot be read is no error")
	}
}

// A cancelled run says so.
func TestCodexStopsWhenItIsCancelled(t *testing.T) {
	root := t.TempDir()
	write(t, root, rolloutName("10-00-00", thread), rollout(thread, thread, "10-00-00", "/w", "m", 2))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stats, err := backfill.RunCodex(ctx, &codex.Capture{Store: memsession.New(), AccountID: "acc", Root: codex.Root(root)}, quietLogger())
	if !errors.Is(err, context.Canceled) || stats.Files != 0 {
		t.Errorf("stats = %+v, err = %v", stats, err)
	}
}
