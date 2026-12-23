package backfill_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/backfill"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

// A session the store holds under another account is left out whole and
// counted as such, and the first account goes on backfilling it.
func TestRunLeavesOutASessionOfAnotherAccount(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, store session.Store) {
		ctx := context.Background()
		dir := t.TempDir()
		write := func(n int) {
			writeSession(t, dir, "-Users-test-myproject", sessionID, strings.Repeat(`{"type":"user"}`+"\n", n))
		}
		count := func(account string) int {
			t.Helper()
			n, err := store.CountTranscriptLines(ctx, account, sessionID)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		write(2)
		run(t, store, dir, "acc-1", nil)
		write(5)
		writeSession(t, dir, "-Users-test-myproject", "new-session", `{"type":"user"}`+"\n")

		var logs bytes.Buffer
		stats, err := backfill.Run(ctx, store, dir, "acc-2", nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
		if err != nil {
			t.Fatal(err)
		}
		if stats != (backfill.Stats{Sessions: 1, Lines: 1, LeftOut: 1}) {
			t.Errorf("the second account's stats = %+v", stats)
		}
		if out := logs.String(); strings.Count(out, "\n") != 1 || !strings.Contains(out, "left out") || !strings.Contains(out, sessionID) || strings.Contains(out, "acc-1") {
			t.Errorf("log = %q, want one line that names the session left out", out)
		}
		if n := count("acc-2"); n != 0 {
			t.Errorf("the second account has %d lines of the session", n)
		}
		if _, err := store.GetSession(ctx, "acc-2", sessionID); !errors.Is(err, session.ErrNotFound) {
			t.Errorf("the second account's session: %v", err)
		}

		if stats := run(t, store, dir, "acc-1", nil); stats != (backfill.Stats{Sessions: 1, Lines: 5, LeftOut: 1}) {
			t.Errorf("the first account's stats = %+v", stats)
		}
		if n := count("acc-1"); n != 5 {
			t.Errorf("the first account has %d lines, want 5", n)
		}
	})
}

// A one-person store re-stamps the session, so nothing is left out.
func TestRunFollowsTheLoginInAOnePersonStore(t *testing.T) {
	sessiontest.EachRestampStore(t, func(t *testing.T, store session.Store) {
		dir := t.TempDir()
		writeSession(t, dir, "-Users-test-myproject", sessionID, `{"type":"user"}`+"\n"+`{"type":"user"}`+"\n")
		run(t, store, dir, "unknown", nil)
		if stats := run(t, store, dir, "acc", nil); stats != (backfill.Stats{Sessions: 1, Lines: 2}) {
			t.Errorf("stats = %+v", stats)
		}
		if got := lines(t, store, "acc", sessionID); len(got) != 2 {
			t.Errorf("lines = %d, want 2", len(got))
		}
	})
}

// An excluded session is left out too, and is no error.
func TestRunLeavesOutAnExcludedSession(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "-Users-test-secret", sessionID, `{"type":"user"}`+"\n")
	store, err := redact.FromConfig(memsession.New(), session.Config{ExcludePaths: []string{"/Users/test/secret"}})
	if err != nil {
		t.Fatal(err)
	}
	if stats := run(t, store, dir, "acc", nil); stats != (backfill.Stats{LeftOut: 1}) {
		t.Errorf("stats = %+v", stats)
	}
}
