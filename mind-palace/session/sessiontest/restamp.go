package sessiontest

import (
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
)

// EachRestampStore is EachStore with stores of one person's, whose upserts
// stamp whatever they match with the writer's account (WithRestamp).
func EachRestampStore(t *testing.T, fn func(t *testing.T, st session.Store)) {
	t.Helper()
	eachStore(t, fn, []memsession.Option{memsession.WithRestamp()}, []mongosession.Option{mongosession.WithRestamp()})
}

// RunRestamp executes what a WithRestamp store does otherwise than Run says:
// documents follow the person from "unknown", or no account, to a login and
// from one login to the next.
func RunRestamp(t *testing.T, open func(*testing.T) session.Store) {
	for _, c := range []struct{ name, from, to string }{
		{"documents stored without an account follow the login", "", "acc"},
		{"documents stored under unknown follow the login", "unknown", "acc"},
		{"documents of one login follow the next", "acc", "other"},
	} {
		t.Run(c.name, func(t *testing.T) { restamped(t, open(t), c.from, c.to) })
	}
	t.Run("a line's agent, record and original text follow the writer", func(t *testing.T) { restampedRecord(t, open(t)) })
	t.Run("a session stored if missing follows the writer and keeps the rest", func(t *testing.T) { restampedIfMissing(t, open(t)) })
	t.Run("git info is written whatever account the session is stored under", func(t *testing.T) { restampedGitInfo(t, open(t)) })
}

// restampedRecord: in one person's store the later login's write replaces the
// line, its agent, its record and its original text together.
func restampedRecord(t *testing.T, s session.Store) {
	for _, w := range lineWrites(s) {
		sid := "s-" + w.name
		must(t, w.write(codexLine(sid, 0)))
		must(t, w.write(lineFrom(sid, 0, "other", "b")))
		got := rawLine(t, s, w.collection, sid)
		eq(t, w.name+": account", got["account_id"], "other")
		if hasKey(got, "agent") || hasKey(got, "agent_line") {
			t.Errorf("%s: the line keeps the agent %v or record %v of what it was", w.name, got["agent"], got["agent_line"])
		}
		eq(t, w.name+": original", originalsOf(s, "other", w.name, sid), []session.OriginalLine{{}})
		eq(t, w.name+": originals under the earlier account", originalsOf(s, "acc", w.name, sid), []session.OriginalLine{})
		again := codexLine(sid, 0)
		must(t, w.write(again))
		got = rawLine(t, s, w.collection, sid)
		eq(t, w.name+": account written again", got["account_id"], "acc")
		eq(t, w.name+": agent written again", got["agent"], session.AgentCodex)
		eqRecord(t, s, got)
		eq(t, w.name+": original written again", originalsOf(s, "acc", w.name, sid), []session.OriginalLine{{Original: codexText, OriginalBytes: 40}})
	}
}

// restampedIfMissing is a replayed event of a session that was recorded before
// the login: the record gets the account and nothing else, unless the event is
// of an earlier account itself.
func restampedIfMissing(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "unknown", Cwd: "/a", LastSeen: t0}))
	want := ok(s.GetSession(ctx, "unknown", "s1"))
	want["account_id"] = "acc"
	late := session.Session{SessionID: "s1", AccountID: "acc", Cwd: "/b", TranscriptPath: "/t", LastSeen: t0.Add(-time.Hour), IfMissing: true}
	must(t, s.UpsertSession(ctx, late))
	eq(t, "the record after the login", ok(s.GetSession(ctx, "acc", "s1")), want)

	late.AccountID, late.KeepAccount = "earlier", true
	must(t, s.UpsertSession(ctx, late))
	eq(t, "the record after an event of an earlier account", ok(s.GetSession(ctx, "acc", "s1")), want)

	late.SessionID = "s2"
	must(t, s.UpsertSession(ctx, late))
	eq(t, "cwd of a session without a record", ok(s.GetSession(ctx, "earlier", "s2"))["cwd"], "/b")
}

// restampedGitInfo is a daemon started before the login: its late git lookup
// still names "unknown" when another writer has stamped the session.
func restampedGitInfo(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "unknown", LastSeen: t0}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	must(t, s.SetGitInfoIfMissing(ctx, "unknown", "s1", "git@github.com:a/a.git", "main"))
	must(t, s.SetGitInfoIfMissing(ctx, "unknown", "s1", "git@github.com:b/b.git", "b"))
	got := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "git_origin", got["git_origin"], "git@github.com:a/a.git")
	eq(t, "git_branch", got["git_branch"], "main")
}

func restamped(t *testing.T, s session.Store, from, to string) {
	files := []session.RolloutFile{{ThreadID: "s1", Name: "rollout-1-s1.jsonl", Head: "aa"}}
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: from, Cwd: "/a", RolloutFiles: files, LastSeen: t0}))
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom("s1", 0, from, "a"), lineFrom("s1", 1, from, "a")}))
	must(t, s.UpsertSubagentLines(ctx, []session.SubagentLine{subLineFrom("s1", 0, from, "a"), subLineFrom("s1", 1, from, "a")}))
	must(t, s.UpsertBlob(ctx, blobFrom("s1", "n", from, "a")))

	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: to, GitBranch: "b", LastSeen: t0.Add(time.Hour)}))
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom("s1", 0, to, "b"), lineFrom("s1", 1, to, "b")}))
	must(t, s.UpsertSubagentLine(ctx, subLineFrom("s1", 0, to, "b")))
	must(t, s.UpsertSubagentLines(ctx, []session.SubagentLine{subLineFrom("s1", 1, to, "b")}))
	must(t, s.UpsertBlob(ctx, blobFrom("s1", "n", to, "b")))

	got := ok(s.GetSession(ctx, to, "s1"))
	eq(t, "cwd", got["cwd"], "/a")
	eq(t, "git_branch", got["git_branch"], "b")
	eq(t, "rollout_files", rolloutFiles(t, got), files)
	if !timeOf(t, got, "started_at").Equal(t0) {
		t.Errorf("started_at = %v, want the first upsert's %v", got["started_at"], t0)
	}
	eq(t, "lines", writers(ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: to, SessionID: "s1"}))), []string{"b", "b"})
	eq(t, "subagent lines", writers(ok(s.SubagentLines(ctx, to, "s1", "ag"))), []string{"b", "b"})
	blobs := ok(s.Blobs(ctx, to, "s1"))
	eq(t, "blobs", len(blobs), 1)
	eq(t, "the blob's content", blobs[0]["content"], "b")
	if from != "" {
		_, err := s.GetSession(ctx, from, "s1")
		notFound(t, "the session under the earlier account", err)
	}
}
