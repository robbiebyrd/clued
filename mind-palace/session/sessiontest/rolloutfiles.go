package sessiontest

import (
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

// rolloutFiles are the rollout files of a session as a store returned it.
func rolloutFiles(t *testing.T, d session.Doc) []session.RolloutFile {
	t.Helper()
	out := []session.RolloutFile{}
	for _, f := range docList(t, d, "rollout_files") {
		eq(t, "the fields of a rollout file", len(f), 4)
		thread, _ := f.String("thread_id")
		name, _ := f.String("name")
		head, _ := f.String("head")
		out = append(out, session.RolloutFile{ThreadID: thread, Name: name, FirstSeq: num(f["first_seq"]), Head: head})
	}
	return out
}

// rolloutFilesAreKept: most writes of a session know nothing of its files, so
// one without a list leaves the stored one; one with a list replaces it whole.
func rolloutFilesAreKept(t *testing.T, s session.Store) {
	first := session.RolloutFile{ThreadID: "s1", Name: "rollout-1-s1.jsonl", Head: "aa"}
	child := session.RolloutFile{ThreadID: "child", Name: "rollout-2-child.jsonl", Head: "bb"}
	second := session.RolloutFile{ThreadID: "s1", Name: "rollout-3-s1.jsonl", FirstSeq: 28, Head: "cc"}
	write := func(files ...session.RolloutFile) {
		t.Helper()
		must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", Agent: session.AgentCodex, RolloutFiles: files, LastSeen: t0}))
	}
	check := func(what string, want ...session.RolloutFile) {
		t.Helper()
		eq(t, what, rolloutFiles(t, ok(s.GetSession(ctx, "acc", "s1"))), want)
		eq(t, what+", in the full session", rolloutFiles(t, ok(s.FullSession(ctx, "acc", "s1"))), want)
	}

	write()
	if got := ok(s.GetSession(ctx, "acc", "s1")); hasKey(got, "rollout_files") {
		t.Errorf("a session without rollout files has %v", got["rollout_files"])
	}
	write(first, child)
	check("the first list", first, child)
	write()
	check("after a write without a list", first, child)
	write([]session.RolloutFile{}...)
	check("after a write with an empty list", first, child)
	write(first, child, second)
	check("a longer list", first, child, second)
	write(second)
	check("a shorter list", second)

	// The files are as much the owner's as the rest of the record.
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "other", RolloutFiles: []session.RolloutFile{child}, LastSeen: t0.Add(time.Hour)}))
	check("after another account's write", second)
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s2", AccountID: "acc", LastSeen: t0}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s2", AccountID: "other", RolloutFiles: []session.RolloutFile{child}, LastSeen: t0}))
	if got := ok(s.GetSession(ctx, "acc", "s2")); hasKey(got, "rollout_files") {
		t.Errorf("another account gave the session rollout files: %v", got["rollout_files"])
	}
}
