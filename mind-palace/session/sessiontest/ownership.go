package sessiontest

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
)

// OwnershipCases names the cases of Run about one account's writes meeting
// another account's documents, for RunOnly: a host that puts its own
// decorators around a store runs at least these over the wrapped store.
var OwnershipCases = []string{
	caseSessionOwner, caseLineOwner, caseSubagentOwner, caseBlobOwner, caseUnwrittenKeys,
	caseGitInfo, caseUnownedDocs, caseFirstWriteRace, caseSameAccountRace, caseExclusionOwner,
	caseRecordOwner, caseModelOwner, caseActionOwner, caseOriginalOwner, caseOriginalUnwritten, caseOriginalDelete,
}

const (
	caseSessionOwner    = "a session upsert never changes another account's session"
	caseLineOwner       = "a transcript batch never changes another account's lines and stores its others"
	caseSubagentOwner   = "a subagent write never changes another account's lines and stores its others"
	caseBlobOwner       = "a blob upsert never changes another account's blob"
	caseUnwrittenKeys   = "no account writes under a session another account has, so its owner's later writes are stored"
	caseGitInfo         = "git info is written only when git_origin is missing, and only by the owning account"
	caseUnownedDocs     = "a document stored without an account is not taken by one"
	caseFirstWriteRace  = "of two accounts writing one session at once a single one owns each document"
	caseSameAccountRace = "one account's concurrent upserts of the same documents all succeed"
	caseExclusionOwner  = "one account's excluded session does not exclude another account's"
	caseRecordOwner     = "a write of another account neither sets, changes nor removes the agent and record of a line"
	caseModelOwner      = "the model of a line's record is the account's own"
	caseActionOwner     = "the lines of one action are counted for each account by its own lines"

	caseOriginalOwner     = "no account reads, sets, changes or removes the original text of another account's line"
	caseOriginalUnwritten = "the original text of a line left out takes no key of the session's owner"
	caseOriginalDelete    = "no account deletes the original texts of another account's lines"
)

// lineFrom is a transcript line whose content says who wrote it.
func lineFrom(sid string, seq int, acc, by string) session.TranscriptLine {
	return session.TranscriptLine{SessionID: sid, Seq: seq, AccountID: acc, Line: map[string]any{"type": "user", "by": by}}
}

// byText is the text of lineFrom(…, by).
func byText(by string) string { return `{ "type":"user", "by":"` + by + `" }` }

func subLineFrom(sid string, seq int, acc, by string) session.SubagentLine {
	return session.SubagentLine{SessionID: sid, SubagentID: "ag", Seq: seq, AccountID: acc, Line: map[string]any{"type": "user", "by": by}}
}

func blobFrom(sid, name, acc, by string) session.Blob {
	return session.Blob{SessionID: sid, BlobType: "tool-result", Name: name, Content: by, Encoding: "utf8", AccountID: acc}
}

// writers is who wrote each line, in order.
func writers(docs []session.Doc) []string {
	out := []string{}
	for _, d := range docs {
		by, _ := d.Line().String("by")
		out = append(out, by)
	}
	return out
}

func notFound(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, session.ErrNotFound) {
		t.Errorf("%s: err = %v, want ErrNotFound", what, err)
	}
}

func sessionOwner(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", Cwd: "/a", ProjectPath: "/a", GitOrigin: "git@github.com:a/a.git", LastSeen: t0}))
	must(t, s.SetSessionMeta(ctx, "acc", "s1", session.Doc{"title": "a title"}))
	before := ok(s.GetSession(ctx, "acc", "s1"))

	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "other", Cwd: "/b", ProjectPath: "/b", TranscriptPath: "/b.jsonl",
		GitOrigin: "git@github.com:b/b.git", GitBranch: "b", Agent: session.AgentCodex, Host: &session.HostInfo{Hostname: "b"}, LastSeen: t0.Add(time.Hour)}))

	eq(t, "the owner's session", ok(s.GetSession(ctx, "acc", "s1")), before)
	_, err := s.GetSession(ctx, "other", "s1")
	notFound(t, "the other account's session", err)
	eq(t, "the other account's sessions", len(ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "other"}))), 0)

	// The other account's own sessions are stored, and the owner still
	// writes to its own.
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s2", AccountID: "other", Cwd: "/b", LastSeen: t0}))
	eq(t, "the other account's own session", ok(s.GetSession(ctx, "other", "s2"))["cwd"], "/b")
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", Cwd: "/a2", LastSeen: t0.Add(time.Minute)}))
	eq(t, "the owner's later upsert", ok(s.GetSession(ctx, "acc", "s1"))["cwd"], "/a2")
}

func lineOwner(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom("s1", 0, "acc", "a"), lineFrom("s1", 1, "acc", "a")}))
	for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "search-text", 0)) {
		must(t, s.SetEnrichment(ctx, "transcript_lines", d["_id"], "search-text", "confidential words"))
	}
	before := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))

	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		lineFrom("s2", 0, "other", "b"), lineFrom("s1", 0, "other", "b"), lineFrom("s1", 1, "other", "b"), lineFrom("s2", 1, "other", "b"),
	}))

	eq(t, "the owner's lines", ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"})), before)
	eq(t, "the owner's count", ok(s.CountTranscriptLines(ctx, "acc", "s1")), 2)
	eq(t, "the other account's lines of the owner's session", ok(s.CountTranscriptLines(ctx, "other", "s1")), 0)
	eq(t, "the batch's other lines", writers(ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "other", SessionID: "s2"}))), []string{"b", "b"})
	eq(t, "the other account's hits", len(ok(s.SearchTranscripts(ctx, session.TextQuery{AccountID: "other", Query: "confidential", Limit: 10}))), 0)
	eq(t, "the owner's hits", len(ok(s.SearchTranscripts(ctx, session.TextQuery{AccountID: "acc", Query: "confidential", Limit: 10}))), 2)

	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom("s1", 1, "acc", "a2"), lineFrom("s1", 2, "acc", "a2")}))
	eq(t, "the owner's later write", writers(ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))), []string{"a", "a2", "a2"})
}

func subagentOwner(t *testing.T, s session.Store) {
	must(t, s.UpsertSubagentLines(ctx, []session.SubagentLine{subLineFrom("s1", 0, "acc", "a"), subLineFrom("s1", 1, "acc", "a")}))
	before := ok(s.SubagentLines(ctx, "acc", "s1", "ag"))

	must(t, s.UpsertSubagentLine(ctx, subLineFrom("s1", 0, "other", "b")))
	must(t, s.UpsertSubagentLines(ctx, []session.SubagentLine{
		subLineFrom("s2", 0, "other", "b"), subLineFrom("s1", 0, "other", "b"), subLineFrom("s1", 1, "other", "b"), subLineFrom("s2", 1, "other", "b"),
	}))

	eq(t, "the owner's lines", ok(s.SubagentLines(ctx, "acc", "s1", "ag")), before)
	eq(t, "the other account's subagents of the owner's session", ok(s.SubagentIDs(ctx, "other", "s1")), []string{})
	eq(t, "the batch's other lines", writers(ok(s.SubagentLines(ctx, "other", "s2", "ag"))), []string{"b", "b"})

	must(t, s.UpsertSubagentLine(ctx, subLineFrom("s1", 1, "acc", "a2")))
	eq(t, "the owner's later write", writers(ok(s.SubagentLines(ctx, "acc", "s1", "ag"))), []string{"a", "a2"})
}

func blobOwner(t *testing.T, s session.Store) {
	must(t, s.UpsertBlob(ctx, blobFrom("s1", "n", "acc", "a")))
	before := ok(s.Blobs(ctx, "acc", "s1"))

	must(t, s.UpsertBlob(ctx, blobFrom("s1", "n", "other", "b")))
	must(t, s.UpsertBlob(ctx, blobFrom("s2", "n", "other", "b")))

	eq(t, "the owner's blobs", ok(s.Blobs(ctx, "acc", "s1")), before)
	eq(t, "the other account's blobs of the owner's session", len(ok(s.Blobs(ctx, "other", "s1"))), 0)
	eq(t, "the other account's own blob", ok(s.Blobs(ctx, "other", "s2"))[0]["content"], "b")

	must(t, s.UpsertBlob(ctx, blobFrom("s1", "n", "acc", "a2")))
	eq(t, "the owner's later write", ok(s.Blobs(ctx, "acc", "s1"))[0]["content"], "a2")
}

// unwrittenKeys has another account write the lines, subagent lines and blobs
// of a session that its owner has not written yet; those keys stay free.
func unwrittenKeys(t *testing.T, s session.Store) {
	for _, owner := range []string{"acc", "unknown", ""} {
		sid, own := "s-"+owner, "own-"+owner
		must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: owner, LastSeen: t0}))
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom(sid, 0, owner, "a")}))

		var lines []session.TranscriptLine
		var subs []session.SubagentLine
		for seq := range 4 {
			lines = append(lines, lineFrom(sid, seq, "other", "b"), lineFrom(own, seq, "other", "b"))
			subs = append(subs, subLineFrom(sid, seq, "other", "b"), subLineFrom(own, seq, "other", "b"))
		}
		must(t, s.UpsertTranscriptLines(ctx, lines))
		must(t, s.UpsertSubagentLines(ctx, subs))
		must(t, s.UpsertSubagentLine(ctx, subLineFrom(sid, 4, "other", "b")))
		must(t, s.UpsertBlob(ctx, blobFrom(sid, "n", "other", "b")))
		must(t, s.UpsertBlob(ctx, blobFrom(own, "n", "other", "b")))

		what := fmt.Sprintf(" (owner %q)", owner)
		eq(t, "the other account's lines"+what, ok(s.CountTranscriptLines(ctx, "other", sid)), 0)
		eq(t, "the other account's subagents"+what, ok(s.SubagentIDs(ctx, "other", sid)), []string{})
		eq(t, "the other account's blobs"+what, len(ok(s.Blobs(ctx, "other", sid))), 0)
		// Its writes to a session nobody has a record of are stored.
		eq(t, "the batch's other lines"+what, ok(s.CountTranscriptLines(ctx, "other", own)), 4)
		eq(t, "the batch's other subagent lines"+what, len(ok(s.SubagentLines(ctx, "other", own, "ag"))), 4)
		eq(t, "the other account's own blob"+what, len(ok(s.Blobs(ctx, "other", own))), 1)

		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom(sid, 1, owner, "a"), lineFrom(sid, 2, owner, "a")}))
		must(t, s.UpsertSubagentLines(ctx, []session.SubagentLine{subLineFrom(sid, 0, owner, "a")}))
		must(t, s.UpsertSubagentLine(ctx, subLineFrom(sid, 4, owner, "a")))
		must(t, s.UpsertBlob(ctx, blobFrom(sid, "n", owner, "a")))
		if owner != "" { // a read with no account is every account's
			eq(t, "the owner's lines"+what, writers(ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: owner, SessionID: sid}))), []string{"a", "a", "a"})
			eq(t, "the owner's subagent lines"+what, writers(ok(s.SubagentLines(ctx, owner, sid, "ag"))), []string{"a", "a"})
			eq(t, "the owner's blobs"+what, len(ok(s.Blobs(ctx, owner, sid))), 1)
		}
	}
}

// unownedDocs writes over documents stored with no account and under
// "unknown" (a local store's, before the Claude app names an account).
func unownedDocs(t *testing.T, s session.Store) {
	for _, from := range []string{"", "unknown"} {
		sid := "s-" + from
		must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: from, Cwd: "/a", LastSeen: t0}))
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom(sid, 0, from, "a")}))
		must(t, s.UpsertSubagentLine(ctx, subLineFrom(sid, 0, from, "a")))
		must(t, s.UpsertBlob(ctx, blobFrom(sid, "n", from, "a")))

		must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: "other", Cwd: "/b", LastSeen: t0}))
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom(sid, 0, "other", "b")}))
		must(t, s.UpsertSubagentLine(ctx, subLineFrom(sid, 0, "other", "b")))
		must(t, s.UpsertBlob(ctx, blobFrom(sid, "n", "other", "b")))

		_, err := s.GetSession(ctx, "other", sid)
		notFound(t, fmt.Sprintf("session of %q", from), err)
		eq(t, fmt.Sprintf("lines of %q", from), ok(s.CountTranscriptLines(ctx, "other", sid)), 0)
		eq(t, fmt.Sprintf("subagents of %q", from), ok(s.SubagentIDs(ctx, "other", sid)), []string{})
		eq(t, fmt.Sprintf("blobs of %q", from), len(ok(s.Blobs(ctx, "other", sid))), 0)

		// Who stored them still writes to them.
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom(sid, 0, from, "a2"), lineFrom(sid, 1, from, "a2")}))
		if from != "" { // a read with no account is every account's
			eq(t, "the later write", writers(ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: from, SessionID: sid}))), []string{"a2", "a2"})
		}
	}
}

// together runs the functions at once and reports their errors.
func together(t *testing.T, fns ...func() error) {
	t.Helper()
	start := make(chan struct{})
	errs := make([]error, len(fns))
	var wg sync.WaitGroup
	for i, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = fn()
		}()
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		must(t, err)
	}
}

func firstWriteRace(t *testing.T, s session.Store) {
	const seqs = 20
	accounts := []string{"acc", "other"}
	for round := range 10 {
		sid := fmt.Sprintf("s%d", round)
		var fns []func() error
		for _, acc := range accounts {
			var lines []session.TranscriptLine
			var subs []session.SubagentLine
			for seq := range seqs {
				l, sub := lineFrom(sid, seq, acc, acc), subLineFrom(sid, seq, acc, acc)
				l.Original = byText(acc)
				sub.Original = l.Original
				lines, subs = append(lines, l), append(subs, sub)
			}
			fns = append(fns,
				func() error {
					return s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: acc, Cwd: "/" + acc, LastSeen: t0})
				},
				func() error { return s.UpsertTranscriptLines(ctx, lines) },
				func() error { return s.UpsertSubagentLines(ctx, subs) },
				func() error { return s.UpsertBlob(ctx, blobFrom(sid, "n", acc, acc)) },
			)
		}
		together(t, fns...)

		var owners, seen []string
		subs, blobs := 0, 0
		for _, acc := range accounts {
			for _, subagent := range []string{"", "ag"} {
				for _, l := range ok(s.OriginalLines(ctx, session.OriginalQuery{AccountID: acc, SessionID: sid, SubagentID: subagent})) {
					eq(t, "the writer of the original", l.Original, byText(acc))
				}
			}
			if d, err := s.GetSession(ctx, acc, sid); err == nil {
				owners = append(owners, acc)
				eq(t, "the owner's cwd", d["cwd"], "/"+acc)
			}
			for _, d := range ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: acc, SessionID: sid})) {
				eq(t, "the line's writer", writers([]session.Doc{d}), []string{acc})
				seen = append(seen, fmt.Sprintf("%02d", num(d["seq"])))
			}
			for _, d := range ok(s.SubagentLines(ctx, acc, sid, "ag")) {
				eq(t, "the subagent line's writer", writers([]session.Doc{d}), []string{acc})
				subs++
			}
			for _, d := range ok(s.Blobs(ctx, acc, sid)) {
				eq(t, "the blob's writer", d["content"], acc)
				blobs++
			}
		}
		eq(t, "owners", len(owners), 1)
		slices.Sort(seen)
		eq(t, "each line once", len(slices.Compact(seen)), seqs)
		eq(t, "subagent lines", subs, seqs)
		eq(t, "blobs", blobs, 1)
	}
}

func sameAccountRace(t *testing.T, s session.Store) {
	const seqs = 20
	for round := range 10 {
		sid := fmt.Sprintf("s%d", round)
		var fns []func() error
		for range 4 {
			var lines []session.TranscriptLine
			var subs []session.SubagentLine
			for seq := range seqs {
				lines = append(lines, lineFrom(sid, seq, "acc", "a"))
				subs = append(subs, subLineFrom(sid, seq, "acc", "a"))
			}
			fns = append(fns,
				func() error {
					return s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: "acc", LastSeen: t0})
				},
				func() error { return s.UpsertTranscriptLines(ctx, lines) },
				func() error { return s.UpsertSubagentLines(ctx, subs) },
				func() error { return s.UpsertSubagentLine(ctx, subLineFrom(sid, 0, "acc", "a")) },
				func() error { return s.UpsertBlob(ctx, blobFrom(sid, "n", "acc", "a")) },
			)
		}
		// Each writer names a field of its own, so a write lost to a race
		// is missing from the record.
		fns = append(fns,
			func() error {
				return s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: "acc", Cwd: "/a", LastSeen: t0})
			},
			func() error {
				return s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: "acc", GitBranch: "b", LastSeen: t0})
			})
		together(t, fns...)
		got := ok(s.GetSession(ctx, "acc", sid))
		eq(t, "cwd", got["cwd"], "/a")
		eq(t, "git_branch", got["git_branch"], "b")
		eq(t, "lines", ok(s.CountTranscriptLines(ctx, "acc", sid)), seqs)
		eq(t, "subagent lines", len(ok(s.SubagentLines(ctx, "acc", sid, "ag"))), seqs)
		eq(t, "blobs", len(ok(s.Blobs(ctx, "acc", sid))), 1)
	}
}

// exclusionOwner puts the redacting store over s, as every host does, and
// has another account name the owner's session under an excluded path.
func exclusionOwner(t *testing.T, s session.Store) {
	st, err := redact.FromConfig(s, session.Config{ExcludePaths: []string{"/excluded"}})
	must(t, err)
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", Cwd: "/a", LastSeen: t0}))

	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "other", Cwd: "/excluded", LastSeen: t0}))
	must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "other", "hook_event_name": "Stop", "cwd": "/excluded/x", "created_at": t0}))
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: "other", Line: map[string]any{"cwd": "/excluded"}}}))
	must(t, st.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "ag", AccountID: "other", Line: map[string]any{"cwd": "/excluded"}}))
	// A line of another agent is excluded by the folder sent with it, and by
	// an address nobody can decode.
	for i, cwd := range []string{"/excluded", "file:///%00/bad/path/!"} {
		for _, w := range lineWrites(st) {
			sid := fmt.Sprintf("codex-%d-%s", i, w.name)
			must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: "acc", LastSeen: t0}))
			line := codexLine(sid, 0)
			line.AccountID, line.Cwd = "other", cwd
			must(t, w.write(line))
			line.AccountID, line.Cwd = "acc", "/a"
			must(t, w.write(line))
			eq(t, w.name+": who has the line after an excluded one in "+cwd, rawLine(t, s, w.collection, sid)["account_id"], "acc")
			eq(t, w.name+": its original", originalsOf(s, "acc", w.name, sid), []session.OriginalLine{{Original: codexText, OriginalBytes: 40}})
		}
	}

	later := t0.Add(time.Hour)
	must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", TranscriptPath: "/a.jsonl", LastSeen: t0}))
	must(t, st.TouchSession(ctx, "acc", "s1", later))
	must(t, st.SetSessionMeta(ctx, "acc", "s1", session.Doc{"title": "t"}))
	must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{lineFrom("s1", 0, "acc", "a")}))
	must(t, st.UpsertSubagentLine(ctx, subLineFrom("s1", 0, "acc", "a")))
	must(t, st.UpsertSubagentLines(ctx, []session.SubagentLine{subLineFrom("s1", 1, "acc", "a")}))
	must(t, st.UpsertBlob(ctx, blobFrom("s1", "n", "acc", "a")))
	must(t, st.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "hook_event_name": session.LimitsEventName, "cwd": "/a", "created_at": t0}))
	inserted := ok(st.InsertOtelEvents(ctx, []session.OtelEvent{{SessionID: "s1", AccountID: "acc", Name: "api_request", Timestamp: t0}}))

	got := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "transcript_path", got["transcript_path"], "/a.jsonl")
	eq(t, "title", got["title"], "t")
	if !timeOf(t, got, "last_seen").Equal(later) {
		t.Errorf("last_seen = %v, want %v", got["last_seen"], later)
	}
	eq(t, "lines", ok(s.CountTranscriptLines(ctx, "acc", "s1")), 1)
	eq(t, "subagent lines", len(ok(s.SubagentLines(ctx, "acc", "s1", "ag"))), 2)
	eq(t, "blobs", len(ok(s.Blobs(ctx, "acc", "s1"))), 1)
	eq(t, "hook events", len(ok(s.LimitSamples(ctx, session.LimitQuery{AccountID: "acc", Limit: 10}))), 1)
	eq(t, "telemetry events", inserted, 1)

	// The other account's part stays excluded.
	must(t, st.UpsertBlob(ctx, blobFrom("s1", "m", "other", "b")))
	eq(t, "the excluded account's lines", ok(s.CountTranscriptLines(ctx, "other", "s1")), 0)
	eq(t, "the excluded account's blobs", len(ok(s.Blobs(ctx, "other", "s1"))), 0)
}

// recordOwner: a write sets the line, its agent and its record as one unit
// and removes those it does not have; on another account's line it does
// neither, whether the session has a record or only the line does.
func recordOwner(t *testing.T, s session.Store) {
	for _, recorded := range []bool{false, true} {
		for _, w := range lineWrites(s) {
			for _, c := range []struct {
				name          string
				theirs, other func(sid string) session.TranscriptLine
			}{
				{"a Claude Code line over a Codex one",
					func(sid string) session.TranscriptLine { return codexLine(sid, 0) },
					func(sid string) session.TranscriptLine { return lineFrom(sid, 0, "other", "b") }},
				{"a Codex line over a Claude Code one",
					func(sid string) session.TranscriptLine { return lineFrom(sid, 0, "acc", "a") },
					func(sid string) session.TranscriptLine {
						l := codexLine(sid, 0)
						l.AccountID = "other"
						return l
					}},
			} {
				what := fmt.Sprintf("%s: %s, session recorded: %v", w.name, c.name, recorded)
				if recorded {
					must(t, s.UpsertSession(ctx, session.Session{SessionID: what, AccountID: "acc", LastSeen: t0}))
				}
				must(t, w.write(c.theirs(what)))
				before := rawLine(t, s, w.collection, what)
				must(t, w.write(c.other(what)))
				eq(t, what, rawLine(t, s, w.collection, what), before)
			}
		}
	}
}

// modelOwner has two accounts' lines in one session, as an id both wrote
// before either had a record of it.
func modelOwner(t *testing.T, s session.Store) {
	if _, remote := s.(recordsStayBehind); remote {
		return // no record reaches the store, and only a record has a Codex model
	}
	recording := linestore.Wrap(s)
	turn := func(acc string, seq int, model string) {
		t.Helper()
		must(t, recording.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Seq: seq, AccountID: acc, Agent: session.AgentCodex, Cwd: "/a",
			Line: map[string]any{"type": "turn_context", "payload": map[string]any{"cwd": "/a", "model": model}}}}))
	}
	turn("acc", 0, "gpt-acc")
	turn("", 1, "gpt-none")
	turn("other", 2, "gpt-other")
	for _, c := range []struct {
		account string
		seq     int
		want    string
	}{
		{"acc", -1, "gpt-acc"}, {"other", -1, "gpt-other"}, {"other", 2, ""}, {"third", -1, ""}, {"", -1, "gpt-none"},
	} {
		what := fmt.Sprintf("model for %q below %d", c.account, c.seq)
		eq(t, what, ok(s.LastModelBefore(ctx, c.account, "s1", c.seq, time.Time{})), c.want)
		eq(t, what+", with a time", ok(s.LastModelBefore(ctx, c.account, "s1", c.seq, time.Now().Add(time.Minute))), c.want)
	}
}

// actionOwner: two accounts' lines name the same action of the same session.
// Neither hides the other's, nor moves it to another hour.
func actionOwner(t *testing.T, s session.Store) {
	for seq, l := range []struct {
		acc string
		at  time.Time
	}{{"other", hour0}, {"acc", hour0.Add(time.Hour)}, {"acc", hour0.Add(2 * time.Hour)}} {
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Seq: seq, AccountID: l.acc, Agent: session.AgentCodex, Cwd: "/a",
			Line: map[string]any{"type": "response_item", "timestamp": l.at.Format(time.RFC3339Nano)}}}))
		enrichLine(t, s, "s1", seq, "error-flag", session.Doc{"is_error": true, "error_type": "tool_failure", "tool_use_id": "c1"})
	}
	for acc, want := range map[string][]string{"acc": {"11:00/tool_failure=1"}, "other": {"10:00/tool_failure=1"}, "third": {}} {
		eq(t, "errors of "+acc, hourCountKeys(ok(s.ErrorCounts(ctx, session.CountQuery{AccountID: acc}))), want)
	}
}

// originalsOf are the original texts the account reads of the lines that the
// write w of lineWrites stored.
func originalsOf(s session.Store, account, w, sid string) []session.OriginalLine {
	return ok(s.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: sid, SubagentID: writtenAs[w]}))
}

// originalOwner: the original text goes with its line. A write of another
// account over it is no error, and every reader finds what it found before,
// whether the session has a record or only the line does.
func originalOwner(t *testing.T, s session.Store) {
	for _, owner := range []string{"acc", "unknown", ""} {
		for _, recorded := range []bool{false, true} {
			for _, w := range lineWrites(s) {
				for _, c := range []struct{ name, theirs, others string }{
					{"over an original", codexText, `{"by":"other"}`},
					{"without one, over an original", codexText, ""},
					{"over a line without one", "", `{"by":"other"}`},
				} {
					sid := fmt.Sprintf("%s of %q, %s, session recorded: %v", w.name, owner, c.name, recorded)
					line := func(account, text string) session.TranscriptLine {
						l := codexLine(sid, 0)
						if text != "" {
							l = withText(t, l, text)
						}
						l.AccountID, l.Original, l.OriginalBytes = account, text, 2*len(text)
						return l
					}
					if recorded {
						must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: owner, LastSeen: t0}))
					}
					must(t, w.write(line(owner, c.theirs)))
					must(t, w.write(line("other", c.others)))

					eq(t, sid+": the owner reads", originalsOf(s, owner, w.name, sid), []session.OriginalLine{{Original: c.theirs, OriginalBytes: 2 * len(c.theirs)}})
					for _, account := range []string{"other", "third", "acc", "unknown", ""} {
						if account != owner {
							eq(t, fmt.Sprintf("%s: %q reads", sid, account), originalsOf(s, account, w.name, sid), []session.OriginalLine{})
						}
					}
					must(t, w.write(line(owner, `{"later":1}`)))
					eq(t, sid+": the owner's later write", originalsOf(s, owner, w.name, sid), []session.OriginalLine{{Original: `{"later":1}`, OriginalBytes: 22}})
				}
			}
		}
	}
}

// originalUnwritten: of a batch, the lines for a session that another account
// has a record of are left out with their texts, and the others keep theirs.
func originalUnwritten(t *testing.T, s session.Store) {
	const theirs, own = "theirs", "own"
	must(t, s.UpsertSession(ctx, session.Session{SessionID: theirs, AccountID: "acc", LastSeen: t0}))
	batch := func(account string, sids ...string) {
		t.Helper()
		var lines []session.TranscriptLine
		var subs []session.SubagentLine
		for seq := range 2 {
			for _, sid := range sids {
				l, sub := lineFrom(sid, seq, account, account), subLineFrom(sid, seq, account, account)
				l.Original = byText(account)
				sub.Original = l.Original
				lines, subs = append(lines, l), append(subs, sub)
			}
		}
		must(t, s.UpsertTranscriptLines(ctx, lines))
		must(t, s.UpsertSubagentLines(ctx, subs))
	}
	check := func(what, account, sid string, want ...session.OriginalLine) {
		t.Helper()
		for _, subagent := range []string{"", "ag"} {
			got := ok(s.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: sid, SubagentID: subagent}))
			eq(t, what+", subagent "+subagent, got, append([]session.OriginalLine{}, want...))
		}
	}
	batch("other", theirs, own)
	check("the other account of the owner's session", "other", theirs)
	check("the owner before a write", "acc", theirs)
	check("the batch's other lines", "other", own, session.OriginalLine{Original: byText("other")}, session.OriginalLine{Seq: 1, Original: byText("other")})
	batch("acc", theirs)
	check("the owner after its write", "acc", theirs, session.OriginalLine{Original: byText("acc")}, session.OriginalLine{Seq: 1, Original: byText("acc")})
}

// originalDelete has three writers' lines in one session, as an id they all
// wrote before anyone had a record of it.
func originalDelete(t *testing.T, s session.Store) {
	for name, del := range map[string]func(account, sid string){
		"DeleteSessions": func(account, sid string) {
			ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: account, SessionIDs: []string{sid}}))
		},
		"PurgeContent":  func(account, sid string) { ok(s.PurgeContent(ctx, account, []string{sid})) },
		"DeleteAccount": func(account, _ string) { ok(s.DeleteAccount(ctx, account)) },
	} {
		for _, w := range lineWrites(s) {
			sid := name + " " + w.name
			for seq, account := range []string{"acc", "other", ""} {
				l := codexLine(sid, seq)
				l.AccountID = account
				must(t, w.write(l))
			}
			del("other", sid)
			eq(t, sid+": who deleted its own", originalsOf(s, "other", w.name, sid), []session.OriginalLine{})
			eq(t, sid+": the other account", originalsOf(s, "acc", w.name, sid), []session.OriginalLine{{Original: codexText, OriginalBytes: 40}})
			eq(t, sid+": no account", originalsOf(s, "", w.name, sid), []session.OriginalLine{{Seq: 2, Original: codexText, OriginalBytes: 40}})
		}
	}
}
