package sessionsource

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/enrich"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
	"github.com/robbiebyrd/clued/mind-palace/session/memory"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

const testAccount = "acct-1"

var t0 = time.Date(2026, 9, 9, 14, 0, 0, 0, time.UTC)

// seedSessions stores, for acct-1: two alpha sessions (a-new an hour newer
// than a-old), one beta session, a session whose cwd holds regexp
// metacharacters, two look-alikes an unquoted pattern would match, and, for
// acct-2, a delta session. a-new has three Bash events, one a duplicate.
func seedSessions(t *testing.T) session.Store {
	t.Helper()
	ctx := context.Background()
	st := memsession.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []session.Session{
		{SessionID: "a-old", AccountID: testAccount, Cwd: "/work/alpha", LastSeen: t0},
		{SessionID: "a-new", AccountID: testAccount, ProjectPath: "/work/alpha", Cwd: "/work/alpha", LastSeen: t0.Add(time.Hour)},
		{SessionID: "b", AccountID: testAccount, ProjectPath: "/work/beta", Cwd: "/work/beta", LastSeen: t0},
		{SessionID: "meta", AccountID: testAccount, Cwd: "/work/a+b (x)", LastSeen: t0},
		{SessionID: "aab", AccountID: testAccount, Cwd: "/work/aab", LastSeen: t0.Add(2 * time.Hour)},
		{SessionID: "trap", AccountID: testAccount, Cwd: "/work/aab x", LastSeen: t0.Add(3 * time.Hour)},
		{SessionID: "other", AccountID: "acct-2", Cwd: "/work/delta", LastSeen: t0.Add(4 * time.Hour)},
	} {
		must(st.UpsertSession(ctx, s))
	}
	for i, c := range []string{"go test ./...", "ls -la", "go test ./..."} {
		must(st.InsertHookEvent(ctx, session.Doc{
			"session_id": "a-new", "account_id": testAccount, "tool_name": "Bash",
			"tool_input": map[string]any{"command": c}, "agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Bash", "kind": "shell", "command": c}}, "created_at": t0.Add(time.Duration(i) * time.Minute),
		}))
	}
	// Memory records: two for alpha (the handoff newer), one for beta and
	// one of another account's session.
	for i, m := range []struct{ sid, acct, kind, text, hash string }{
		{"a-new", testAccount, "entry", "## 09:15 | main\nFixed the restart", "h1"},
		{"a-new", testAccount, "handoff", "Next: wire the listener", "h2"},
		{"b", testAccount, "entry", "beta note", "h3"},
		{"other", "acct-2", "entry", "delta note", "h4"},
	} {
		must(st.InsertHookEvent(ctx, session.Doc{
			"session_id": m.sid, "account_id": m.acct, "hook_event_name": session.MemoryEventName, "cwd": "/work/x",
			"memory":     map[string]any{"kind": m.kind, "file": "now.md", "text": m.text, "hash": m.hash, "branch": "main", "day": "2026-09-09"},
			"created_at": t0.Add(time.Duration(i) * time.Minute),
		}))
	}
	return st
}

func noOrigin(t *testing.T) {
	t.Helper()
	prev := Origin
	Origin = func(context.Context, string) string { return "" }
	t.Cleanup(func() { Origin = prev })
}

func TestBundleReturnsTheProjectsLegacyMemoryWhileItHasNoNativeRecord(t *testing.T) {
	noOrigin(t)
	ctx := context.Background()
	st := seedSessions(t)
	src := New(connectTo(st), testAccount)
	defer src.Close(ctx)
	notes, err := src.Bundle(ctx, "/work/alpha", 1500, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 2 || notes[0].Kind != "handoff" || notes[0].Text != "Next: wire the listener" || notes[1].Text != "## 09:15 | main\nFixed the restart" || !notes[0].Legacy {
		t.Fatalf("notes = %+v", notes)
	}
	if notes, _ := src.Bundle(ctx, "/work/nowhere", 1500, false); len(notes) != 0 {
		t.Errorf("unknown project = %+v", notes)
	}
	if notes, err := src.Bundle(ctx, "", 1500, false); err != nil || len(notes) != 0 {
		t.Errorf("empty cwd = %+v, %v", notes, err)
	}
	other := New(connectTo(seedSessions(t)), "acct-2")
	defer other.Close(ctx)
	if notes, _ := other.Bundle(ctx, "/work/alpha", 1500, false); len(notes) != 0 {
		t.Errorf("another account sees alpha's memory: %+v", notes)
	}
	// A native record replaces the legacy ones.
	svc := &memory.Service{Store: st, AccountID: testAccount}
	if _, err := svc.Remember(ctx, "/work/alpha", "pinned", "Always run make check.", false); err != nil {
		t.Fatal(err)
	}
	notes, _ = src.Bundle(ctx, "/work/alpha", 1500, true)
	if len(notes) != 1 || notes[0].Kind != "memory-pinned" || notes[0].Legacy {
		t.Errorf("native bundle = %+v", notes)
	}
}

func connectTo(st session.Store) func(context.Context) (session.Store, error) {
	return func(context.Context) (session.Store, error) { return st, nil }
}

func TestCurrentReturnsNewestSessionOfCwd(t *testing.T) {
	ctx := context.Background()
	src := New(connectTo(seedSessions(t)), testAccount)
	defer src.Close(ctx)

	snap, err := src.Current(ctx, "/work/alpha")
	if err != nil {
		t.Fatalf("Current: %v", err)
	}
	if snap == nil || snap.SessionID != "a-new" {
		t.Fatalf("snapshot = %+v, want session a-new", snap)
	}
	if want := []string{"go test ./...", "ls -la"}; !reflect.DeepEqual(snap.TopCommands, want) {
		t.Errorf("TopCommands = %v, want %v", snap.TopCommands, want)
	}
	if !snap.LastSeen.Equal(t0.Add(time.Hour)) {
		t.Errorf("LastSeen = %v, want %v", snap.LastSeen, t0.Add(time.Hour))
	}
	if snap.StartedAt.IsZero() {
		t.Errorf("StartedAt is zero, want the session's started_at")
	}

	beta, err := src.Current(ctx, "/work/beta")
	if err != nil || beta == nil || beta.SessionID != "b" {
		t.Fatalf("beta = %+v, %v", beta, err)
	}
	if beta.TopCommands == nil || len(beta.TopCommands) != 0 {
		t.Errorf("TopCommands of a session without commands = %#v, want empty non-nil", beta.TopCommands)
	}
}

func TestCurrentWithoutSessionIsNil(t *testing.T) {
	ctx := context.Background()
	src := New(connectTo(seedSessions(t)), testAccount)
	defer src.Close(ctx)

	for _, cwd := range []string{"/work/gamma", "/work/delta", "/work/alph", "work/alpha"} {
		snap, err := src.Current(ctx, cwd)
		if err != nil || snap != nil {
			t.Errorf("Current(%q) = %+v, %v; want nil, nil", cwd, snap, err)
		}
	}
}

func TestCurrentEmptyCwdDoesNotConnect(t *testing.T) {
	ctx := context.Background()
	connects := 0
	src := New(func(context.Context) (session.Store, error) {
		connects++
		return memsession.New(), nil
	}, testAccount)

	snap, err := src.Current(ctx, "")
	if err != nil || snap != nil {
		t.Fatalf("Current(\"\") = %+v, %v; want nil, nil", snap, err)
	}
	if connects != 0 {
		t.Errorf("connect called %d times, want 0", connects)
	}
	if err := src.Close(ctx); err != nil {
		t.Errorf("Close without a store: %v", err)
	}
}

func TestConnectFailureIsRetried(t *testing.T) {
	ctx := context.Background()
	st := seedSessions(t)
	boom := errors.New("mongo down")
	connects := 0
	src := New(func(context.Context) (session.Store, error) {
		connects++
		if connects == 1 {
			return nil, boom
		}
		return st, nil
	}, testAccount)
	defer src.Close(ctx)

	if _, err := src.Current(ctx, "/work/alpha"); !errors.Is(err, boom) {
		t.Fatalf("first Current error = %v, want %v", err, boom)
	}
	snap, err := src.Current(ctx, "/work/alpha")
	if err != nil || snap == nil || snap.SessionID != "a-new" {
		t.Fatalf("second Current = %+v, %v", snap, err)
	}
	if _, err := src.Current(ctx, "/work/beta"); err != nil {
		t.Fatal(err)
	}
	if connects != 2 {
		t.Errorf("connect called %d times, want 2 (one failure, then once)", connects)
	}
}

func TestCurrentQuotesRegexpMetacharacters(t *testing.T) {
	ctx := context.Background()
	src := New(connectTo(seedSessions(t)), testAccount)
	defer src.Close(ctx)

	for cwd, want := range map[string]string{
		"/work/a+b (x)": "meta",
		"/work/aab":     "aab",
		"/work/aab x":   "trap",
	} {
		snap, err := src.Current(ctx, cwd)
		if err != nil {
			t.Fatalf("Current(%q): %v", cwd, err)
		}
		if snap == nil || snap.SessionID != want {
			t.Errorf("Current(%q) = %+v, want session %s", cwd, snap, want)
		}
	}
}

func TestCurrentIsScopedToAccount(t *testing.T) {
	ctx := context.Background()
	st := seedSessions(t)

	mine := New(connectTo(st), testAccount)
	if snap, err := mine.Current(ctx, "/work/delta"); err != nil || snap != nil {
		t.Errorf("acct-1 sees acct-2's session: %+v, %v", snap, err)
	}
	theirs := New(connectTo(st), "acct-2")
	snap, err := theirs.Current(ctx, "/work/delta")
	if err != nil || snap == nil || snap.SessionID != "other" {
		t.Errorf("acct-2 Current(/work/delta) = %+v, %v; want session other", snap, err)
	}
	if snap, err := theirs.Current(ctx, "/work/alpha"); err != nil || snap != nil {
		t.Errorf("acct-2 sees acct-1's session: %+v, %v", snap, err)
	}
}

func TestTimeOfHandlesEveryRepresentation(t *testing.T) {
	at := t0.Add(5 * time.Minute)
	for name, v := range map[string]any{
		"time":    at,
		"pointer": &at,
		"string":  at.Format(time.RFC3339Nano),
	} {
		if got := timeOf(session.Doc{"k": v}, "k"); !got.Equal(at) {
			t.Errorf("%s: timeOf = %v, want %v", name, got, at)
		}
	}
	var nilTime *time.Time
	for name, v := range map[string]any{"missing": nil, "nil pointer": nilTime, "number": 42, "junk": "yesterday"} {
		if got := timeOf(session.Doc{"k": v}, "k"); !got.IsZero() {
			t.Errorf("%s: timeOf = %v, want zero", name, got)
		}
	}
}

func TestBundleEndsWithYesterdaysDigestWithinBudget(t *testing.T) {
	noOrigin(t)
	ctx := context.Background()
	st := seedSessions(t)
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	for _, day := range []string{yesterday, "2020-01-01"} {
		if err := st.InsertHookEvent(ctx, session.Doc{
			"account_id": testAccount, "hook_event_name": session.MemoryEventName, "created_at": time.Now(),
			"memory": map[string]any{"kind": "digest", "file": "digest/" + day + ".md", "text": "## Context\nRetro of " + day + strings.Repeat(" more", 400), "hash": "d-" + day, "day": day, "scope": "day", "from": day, "to": day},
		}); err != nil {
			t.Fatal(err)
		}
	}
	src := New(connectTo(st), testAccount)
	defer src.Close(ctx)
	notes, err := src.Bundle(ctx, "/work/alpha", 300, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 3 || notes[2].Kind != "digest" || notes[2].Day != yesterday || !strings.HasPrefix(notes[2].Text, "## Context\nRetro of "+yesterday) {
		t.Fatalf("notes = %+v", notes)
	}
	total := 0
	for _, n := range notes {
		total += len(n.Text)
	}
	if total > 300*memory.CharsPerToken {
		t.Errorf("bundle is %d characters, over the budget", total)
	}
	if compact, _ := src.Bundle(ctx, "/work/alpha", 300, true); len(compact) != 1 || compact[0].Kind != "handoff" {
		t.Errorf("compact bundle = %+v (no digest after a compaction)", compact)
	}
}

// lightStore fails every store call SessionContext needs beyond the find and
// the Bash events, so Current only passes if the snapshot skips them.
type lightStore struct{ session.Store }

var errHeavy = errors.New("heavy store call")

func (lightStore) GetSession(context.Context, string, string) (session.Doc, error) {
	return nil, errHeavy
}

func (lightStore) TranscriptLines(context.Context, session.LineQuery) ([]session.Doc, error) {
	return nil, errHeavy
}

func (lightStore) MemoryEvents(context.Context, session.MemoryQuery) ([]session.Doc, error) {
	return nil, errHeavy
}

func (lightStore) Activities(context.Context, session.ActivityQuery) ([]session.Doc, error) {
	return nil, errHeavy
}

func TestCurrentSkipsTheFullSessionContext(t *testing.T) {
	ctx := context.Background()
	src := New(connectTo(lightStore{seedSessions(t)}), testAccount)
	defer src.Close(ctx)

	snap, err := src.Current(ctx, "/work/alpha")
	if err != nil {
		t.Fatalf("Current made a store call the snapshot does not need: %v", err)
	}
	if snap == nil || snap.SessionID != "a-new" {
		t.Fatalf("snapshot = %+v, want session a-new", snap)
	}
	if want := []string{"go test ./...", "ls -la"}; !reflect.DeepEqual(snap.TopCommands, want) {
		t.Errorf("TopCommands = %v, want %v", snap.TopCommands, want)
	}
	if !snap.LastSeen.Equal(t0.Add(time.Hour)) || snap.Hotness == "" {
		t.Errorf("LastSeen = %v, Hotness = %q; want the found session's fields", snap.LastSeen, snap.Hotness)
	}
}

func TestTouchesMapsTheSessionsThatEditedThePaths(t *testing.T) {
	ctx := context.Background()
	const origin = "git@github.com:o/r.git"
	prev := Origin
	Origin = func(_ context.Context, dir string) string {
		if dir == "/p/r" {
			return origin
		}
		return ""
	}
	t.Cleanup(func() { Origin = prev })

	st := memsession.New()
	since := t0
	for _, s := range []session.Session{
		{SessionID: "wt", AccountID: testAccount, ProjectPath: "/w/x", Cwd: "/w/x", GitOrigin: origin, LastSeen: since.Add(time.Hour)},
		{SessionID: "main", AccountID: testAccount, ProjectPath: "/p/r", Cwd: "/p/r", GitOrigin: origin, LastSeen: since.Add(time.Hour)},
		{SessionID: "other", AccountID: "acct-2", ProjectPath: "/p/r", Cwd: "/p/r", GitOrigin: origin, LastSeen: since.Add(time.Hour)},
	} {
		if err := st.UpsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(id, acct, path string, added, removed int, at time.Time) {
		t.Helper()
		if err := st.InsertHookEvent(ctx, session.Doc{
			"session_id": id, "account_id": acct, "hook_event_name": "PostToolUse", "tool_name": "Edit",
			"tool_input": session.Doc{"file_path": path}, "created_at": at,
			"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.post", "tool": map[string]any{"name": "Edit", "kind": "file", "files": []any{map[string]any{"path": path, "op": "edit"}}}},
			"enrichments": session.Doc{
				"edit-diff-stats-v2": session.Doc{"files": []any{map[string]any{"file_path": path, "op": "edit", "lines_added": added, "lines_removed": removed}}},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	edit("wt", testAccount, "/w/x/collect/a.go", 4, 1, since.Add(10*time.Minute))
	edit("wt", testAccount, "/w/x/collect/b.go", 2, 0, since.Add(20*time.Minute))
	edit("main", testAccount, "/p/r/collect/b.go", 1, 1, since.Add(5*time.Minute))
	edit("other", "acct-2", "/p/r/collect/a.go", 9, 9, since.Add(30*time.Minute))

	src := New(connectTo(st), testAccount)
	defer src.Close(ctx)
	got, err := src.Touches(ctx, "/p/r", []string{"collect/a.go", "b.go", "collect/b.go"}, since)
	if err != nil {
		t.Fatal(err)
	}
	// Files are the branch's paths the session edited, the most precise
	// one when several match, not the session's absolute paths.
	want := []ctxdata.Touch{
		{SessionID: "wt", FirstTouch: since.Add(10 * time.Minute), LastTouch: since.Add(20 * time.Minute), Files: []string{"collect/a.go", "collect/b.go"}, LinesAdded: 6, LinesRemoved: 1},
		{SessionID: "main", FirstTouch: since.Add(5 * time.Minute), LastTouch: since.Add(5 * time.Minute), Files: []string{"collect/b.go"}, LinesAdded: 1, LinesRemoved: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("touches =\n%+v\nwant\n%+v", got, want)
	}
}

func TestTouchesWithoutOriginDoesNotConnect(t *testing.T) {
	noOrigin(t)
	ctx := context.Background()
	connects := 0
	src := New(func(context.Context) (session.Store, error) {
		connects++
		return memsession.New(), nil
	}, testAccount)
	got, err := src.Touches(ctx, "/p/r", []string{"a.go"}, t0)
	if err != nil || len(got) != 0 || connects != 0 {
		t.Fatalf("Touches = %+v, %v after %d connects; want none and no connect", got, err, connects)
	}
}

// seedLine stores one transcript line of session id at, with its
// activity-kind enrichment and, when result is set, its tool-result-detail.
func seedLine(t *testing.T, st session.Store, id string, seq int, at time.Time, activity, result session.Doc) {
	t.Helper()
	ctx := context.Background()
	line := session.TranscriptLine{SessionID: id, Seq: seq, AccountID: testAccount, Line: map[string]any{"type": "assistant", "timestamp": at.Format(time.RFC3339Nano)}}
	if err := st.UpsertTranscriptLines(ctx, []session.TranscriptLine{line}); err != nil {
		t.Fatal(err)
	}
	enrich := func(name string, value session.Doc) {
		pending, err := st.Unenriched(ctx, "transcript_lines", name, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range pending {
			if d["session_id"] == id && fmt.Sprint(d["seq"]) == fmt.Sprint(seq) {
				if err := st.SetEnrichment(ctx, "transcript_lines", d["_id"], name, value); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	enrich("activity-kind", activity)
	if result != nil {
		enrich("tool-result-detail", result)
	}
}

func TestChecksMapsTheVerification(t *testing.T) {
	ctx := context.Background()
	st := memsession.New()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "v", AccountID: testAccount, ProjectPath: "/repo", Cwd: "/repo", LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	bash := func(id, cmd string) session.Doc {
		return session.Doc{"kind": "bash", "label": "Bash", "detail": cmd, "tool_name": "Bash", "tool_use_id": id}
	}
	result := func(id string, isErr bool) session.Doc {
		return session.Doc{"kind": "result", "label": "result", "detail": "out", "tool_use_id": id, "is_error": isErr}
	}
	seedLine(t, st, "v", 0, base, bash("t1", "cd mind-palace && go vet ./..."), nil)
	seedLine(t, st, "v", 1, base.Add(time.Minute), result("t1", true), session.Doc{"tool": "text", "summary": "Error: Exit code 1"})
	seedLine(t, st, "v", 2, base.Add(2*time.Minute), session.Doc{"kind": "edit", "label": "Edit", "detail": "verify.go", "tool_name": "Edit", "tool_use_id": "e1"}, nil)
	seedLine(t, st, "v", 3, base.Add(3*time.Minute), bash("t2", "go test ./..."), nil)

	src := New(connectTo(st), testAccount)
	defer src.Close(ctx)
	runs, edits, err := src.Checks(ctx, []string{"/repo"}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %+v", runs)
	}
	test, vet := runs[0], runs[1]
	if test.Command != "go test ./..." || test.Status != "unknown" || test.HasExitCode || test.SessionID != "v" || !test.At.Equal(base.Add(3*time.Minute)) {
		t.Errorf("go test = %+v", test)
	}
	if vet.Command != "go vet ./..." || vet.Status != "failed" || !vet.HasExitCode || vet.ExitCode != 1 || vet.Cd != "mind-palace" {
		t.Errorf("go vet = %+v", vet)
	}
	if len(edits) != 1 || edits[0].File != "verify.go" || !edits[0].At.Equal(base.Add(2*time.Minute)) {
		t.Errorf("edits = %+v", edits)
	}

	none, noEdits, err := src.Checks(ctx, nil, time.Hour)
	if err != nil || none == nil || noEdits == nil || len(none)+len(noEdits) != 0 {
		t.Errorf("no dirs = %+v, %+v, %v; want empty lists", none, noEdits, err)
	}
}

func TestChecksReportsAConnectFailure(t *testing.T) {
	boom := errors.New("no store")
	src := New(func(context.Context) (session.Store, error) { return nil, boom }, testAccount)
	if _, _, err := src.Checks(context.Background(), []string{"/repo"}, time.Hour); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the connect failure", err)
	}
}

func TestBudgetTakesTheNewestSessionOfCwdAndLocalMidnight(t *testing.T) {
	ctx := context.Background()
	// 10:00 at UTC-6: local midnight is 06:00 UTC, so today's usage is
	// the UTC day 2026-12-19 on.
	clock := time.Date(2026, 12, 19, 10, 0, 0, 0, time.FixedZone("x", -6*3600))
	prev := now
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = prev })

	st := seedSessions(t)
	sample := func(sid string, pct float64, at time.Time) session.Doc {
		return session.Doc{
			"session_id": sid, "account_id": testAccount, "hook_event_name": session.LimitsEventName, "cwd": "/work/alpha",
			"created_at": at, "model": session.Doc{"id": "claude-opus-5-5"},
			"context_window": session.Doc{"used_percentage": pct, "context_window_size": 200000},
			"rate_limits":    session.Doc{"seven_day": session.Doc{"used_percentage": 40, "resets_at": clock.Add(72 * time.Hour).Unix()}},
		}
	}
	line := func(sid, msg, at string) session.TranscriptLine {
		return session.TranscriptLine{SessionID: sid, Seq: len(msg), AccountID: testAccount, Line: map[string]any{
			"type": "assistant", "timestamp": at,
			"message": map[string]any{"id": msg, "model": "claude-future-9", "role": "assistant", "usage": map[string]any{"input_tokens": 10.0, "output_tokens": 5.0}},
		}}
	}
	for _, ev := range []session.Doc{sample("a-new", 37, clock.Add(-2*time.Minute)), sample("a-old", 50, clock.Add(-time.Minute))} {
		if err := st.InsertHookEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		line("a-new", "m1", "2026-12-19T08:00:00Z"),
		line("a-new", "m22", "2026-12-18T23:00:00Z"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := enrich.Pass(ctx, st, []session.Enricher{enrichers.Usage}, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}

	src := New(connectTo(st), testAccount)
	defer src.Close(ctx)
	b, err := src.Budget(ctx, "/work/alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	if !b.HasContext || b.ContextPct != 37 || b.ContextSize != 200000 || b.Model != "claude-opus-5-5" {
		t.Errorf("no session id: %+v, want a-new's sample (the newest session of the directory)", b)
	}
	if b.SevenDay == nil || b.SevenDay.UsedPct != 40 || b.FiveHour != nil {
		t.Errorf("windows = %+v, %+v", b.FiveHour, b.SevenDay)
	}
	if b.TodayTokens != 15 || b.TodayPriced || !reflect.DeepEqual(b.Unpriced, []string{"claude-future-9"}) {
		t.Errorf("today = %d tokens, priced %v, unpriced %v; want only m1", b.TodayTokens, b.TodayPriced, b.Unpriced)
	}

	if b.ContextFrom != "status-line" || b.ContextTokens != 74000 || b.HasSessionCost {
		t.Errorf("a-new = from %q, %d tokens, session cost %v; want the sample's 37%% of 200k and no cost (m1 is unpriced)", b.ContextFrom, b.ContextTokens, b.HasSessionCost)
	}
	// A session without samples (a VSCode session): the context of its
	// newest request, the size of a-new's sample of the same model, the
	// cost of its usage.
	if err := st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "vs", Seq: 0, AccountID: testAccount, Line: map[string]any{
		"type": "assistant", "timestamp": clock.Add(-time.Minute).UTC().Format(time.RFC3339),
		"message": map[string]any{"id": "v1", "model": "claude-opus-5-5", "role": "assistant", "usage": map[string]any{"input_tokens": 1000.0, "cache_read_input_tokens": 49000.0}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if err := enrich.Pass(ctx, st, []session.Enricher{enrichers.Usage}, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if b, err = src.Budget(ctx, "/work/alpha", "vs"); err != nil || b.ContextFrom != "transcript" || b.ContextTokens != 50000 || b.ContextPct != 25 || b.ContextSize != 200000 ||
		b.Model != "claude-opus-5-5" || !b.HasSessionCost || b.SessionCostFrom != "usage" || b.SessionCostUSD == 0 {
		t.Errorf("vs = %+v, %v; want 25%% of 200k from the transcript and the usage's cost", b, err)
	}

	if b, err = src.Budget(ctx, "/work/alpha", "a-old"); err != nil || b.ContextPct != 50 {
		t.Errorf("a-old = %+v, %v", b, err)
	}
	if b, err = src.Budget(ctx, "/work/gamma", ""); err != nil || b.HasContext || b.SevenDay == nil {
		t.Errorf("no session = %+v, %v; want the account's limits only", b, err)
	}
}

func TestPeersListsTheOriginsLiveAgentsAndSelfsEdits(t *testing.T) {
	ctx := context.Background()
	const origin = "git@github.com:o/r.git"
	prev := Origin
	Origin = func(_ context.Context, dir string) string {
		if dir == "/p/r" || dir == "/p/r-wt" {
			return origin
		}
		return ""
	}
	t.Cleanup(func() { Origin = prev })
	clock := t0.Add(time.Hour)
	prevNow := now
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = prevNow })

	st := memsession.New()
	live := func(id, cwd, state string, ago time.Duration) {
		t.Helper()
		at := clock.Add(-ago)
		if err := st.UpsertSession(ctx, session.Session{SessionID: id, AccountID: testAccount, ProjectPath: cwd, Cwd: cwd,
			GitOrigin: origin, GitBranch: "main", LastSeen: at, Host: &session.HostInfo{Hostname: "dev"}}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := st.SetLiveState(ctx, testAccount, id, state, "test", at); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(id, agent, path string, ago time.Duration) {
		t.Helper()
		ev := session.Doc{
			"session_id": id, "account_id": testAccount, "hook_event_name": "PreToolUse", "tool_name": "Edit",
			"tool_input": session.Doc{"file_path": path}, "created_at": clock.Add(-ago),
			"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.post", "tool": map[string]any{"name": "Edit", "kind": "file", "files": []any{map[string]any{"path": path, "op": "edit"}}}},
			"enrichments": session.Doc{"edit-diff-stats-v2": session.Doc{"files": []any{map[string]any{"file_path": path, "op": "edit", "lines_added": 1}}}},
		}
		if agent != "" {
			ev["agent_event"].(map[string]any)["subagent"] = map[string]any{"id": agent, "type": "general-purpose"}
		}
		if err := st.InsertHookEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	live("me", "/p/r", "working", time.Minute)
	live("wt", "/p/r-wt", "waiting", 5*time.Minute)
	edit("me", "", "/p/r/pkg/mine.go", 2*time.Minute)
	edit("me", "sub1", "/p/r-sub/pkg/a.go", 3*time.Minute)
	edit("wt", "", "/p/r-wt/pkg/mine.go", 4*time.Minute)

	src := New(connectTo(st), testAccount)
	defer src.Close(ctx)
	got, err := src.Peers(ctx, "/p/r", "me", 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	want := peerSetOf("me", []string{"pkg/mine.go"},
		ctxdata.Peer{SessionID: "me", AgentID: "sub1", AgentType: "general-purpose", Agent: "claude-code", Cwd: "/p/r", ProjectPath: "/p/r",
			StartedOn: "main", LiveState: "working", Host: "dev", LastSeen: clock.Add(-3 * time.Minute),
			Files: []string{"/p/r-sub/pkg/a.go"}, Edited: 1},
		ctxdata.Peer{SessionID: "wt", Agent: "claude-code", Cwd: "/p/r-wt", ProjectPath: "/p/r-wt", StartedOn: "main", LiveState: "waiting", Host: "dev",
			LastSeen: clock.Add(-5 * time.Minute), Files: []string{"pkg/mine.go"}, Edited: 1},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("peers =\n%+v\nwant\n%+v", got, want)
	}

	// Without a session id the newest session of the directory is Self.
	if got, err = src.Peers(ctx, "/p/r-wt", "", 30*time.Minute); err != nil || got.Self != "wt" || !reflect.DeepEqual(got.SelfFiles, []string{"pkg/mine.go"}) {
		t.Fatalf("no id: %+v, %v; want wt as Self", got, err)
	}
	for _, p := range got.Items {
		if p.SessionID == "wt" && p.AgentID == "" {
			t.Errorf("Self's main thread listed: %+v", p)
		}
	}
}

// peerSetOf builds a prime.PeerSet for the assertions above.
func peerSetOf(self string, selfFiles []string, items ...ctxdata.Peer) prime.PeerSet {
	return prime.PeerSet{Self: self, SelfFiles: selfFiles, Items: items}
}

func TestPeersWithoutOriginDoesNotConnect(t *testing.T) {
	noOrigin(t)
	ctx := context.Background()
	connects := 0
	src := New(func(context.Context) (session.Store, error) {
		connects++
		return memsession.New(), nil
	}, testAccount)
	got, err := src.Peers(ctx, "/p/r", "", 30*time.Minute)
	if err != nil || len(got.Items) != 0 || got.Self != "" || connects != 0 {
		t.Fatalf("Peers = %+v, %v after %d connects; want none and no connect", got, err, connects)
	}
}

func TestPeersReportsAConnectFailure(t *testing.T) {
	prev := Origin
	Origin = func(context.Context, string) string { return "git@github.com:o/r.git" }
	t.Cleanup(func() { Origin = prev })
	src := New(func(context.Context) (session.Store, error) { return nil, errors.New("down") }, testAccount)
	if _, err := src.Peers(context.Background(), "/p/r", "me", time.Minute); err == nil {
		t.Fatal("want the connect error")
	}
}

// noAgentEvents stands for a store against a server without agent events:
// FileEvents and BashEvents fail with session.ErrAgentEventsUnsupported.
type noAgentEvents struct{ session.Store }

var errTooOld = fmt.Errorf("the clued server is too old; this needs a newer one: %w", session.ErrAgentEventsUnsupported)

func (noAgentEvents) FileEvents(context.Context, session.FileQuery) ([]session.FileRow, error) {
	return nil, errTooOld
}

func (noAgentEvents) BashEvents(context.Context, session.CommandQuery) ([]session.CommandRow, error) {
	return nil, errTooOld
}

func TestCurrentWithoutAgentEventsKeepsTheSnapshotWithANote(t *testing.T) {
	ctx := context.Background()
	src := New(connectTo(noAgentEvents{seedSessions(t)}), testAccount)
	defer src.Close(ctx)
	snap, err := src.Current(ctx, "/work/alpha")
	if err != nil {
		t.Fatalf("Current: %v, want the snapshot without commands", err)
	}
	if snap == nil || snap.SessionID != "a-new" || len(snap.TopCommands) != 0 || snap.CommandsNote != errTooOld.Error() {
		t.Fatalf("snapshot = %+v, want a-new without commands and with the note", snap)
	}
}

func TestPeersWithoutAgentEventsIsANoteNotAnError(t *testing.T) {
	ctx := context.Background()
	prev := Origin
	Origin = func(context.Context, string) string { return "git@github.com:o/r.git" }
	t.Cleanup(func() { Origin = prev })
	st := memsession.New()
	if err := st.UpsertSession(ctx, session.Session{SessionID: "me", AccountID: testAccount, ProjectPath: "/p/r", Cwd: "/p/r",
		GitOrigin: "git@github.com:o/r.git", LastSeen: now()}); err != nil {
		t.Fatal(err)
	}
	src := New(connectTo(noAgentEvents{st}), testAccount)
	defer src.Close(ctx)
	got, err := src.Peers(ctx, "/p/r", "me", 30*time.Minute)
	if err != nil {
		t.Fatalf("Peers: %v, want a note", err)
	}
	if got.Note != errTooOld.Error() || len(got.Items) != 0 || got.Items == nil || got.Self != "me" {
		t.Fatalf("peers = %+v, want no items and the note", got)
	}
	// Any other error still fails.
	if _, err := New(connectTo(failingFiles{st}), testAccount).Peers(ctx, "/p/r", "me", 30*time.Minute); err == nil {
		t.Fatal("Peers swallowed another error")
	}
}

type failingFiles struct{ session.Store }

func (failingFiles) FileEvents(context.Context, session.FileQuery) ([]session.FileRow, error) {
	return nil, errors.New("boom")
}
