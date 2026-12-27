// Package sessiontest is the conformance suite every session.Store adapter
// must pass. It is the Go form of test/integration/mongo.test.ts plus the
// behaviours the use cases rely on, and it uses the session package API only.
//
// Adapters return session.Doc values whose nested objects are map[string]any
// or session.Doc, whose nested lists are []any or []session.Doc, whose time
// fields are time.Time and whose numbers may be int, int32, int64 or float64;
// the suite normalises all of these before comparing.
package sessiontest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/enrichers"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
)

// Run executes the suite; open must return a fresh, empty store each call.
func Run(t *testing.T, open func(*testing.T) session.Store) {
	run(t, open, nil)
}

// RunOnly executes the suite's cases whose name is one of the given
// exact names, so an adapter's own test can pin a few cases by name.
func RunOnly(t *testing.T, open func(*testing.T) session.Store, names ...string) {
	run(t, open, names)
}

func run(t *testing.T, open func(*testing.T) session.Store, only []string) {
	cases := []struct {
		name string
		run  func(*testing.T, session.Store)
	}{
		{"session upsert sets fields and started_at once", sessionUpsert},
		{"session upsert stores host as a nested document", sessionHost},
		{"touch updates last_seen only for the owning account", touchSession},
		{caseGitInfo, gitInfoIfMissing},
		{"get session is scoped to the account", getSessionScoping},
		{"set model writes the model on a change and reports the previous one", setModel},
		{"set model if newest keeps what a newer event said", setModelIfNewest},
		{"upsert if missing leaves a stored session as it is", upsertIfMissing},
		{"set live state writes the state on a change and reports the previous one", setLiveState},
		{"set live state ignores a write older than the latest one it took", setLiveStateOrder},
		{"set live state written concurrently ends in the latest write's state", setLiveStateConcurrent},
		{"set live state orders two writes inside one millisecond", setLiveStateSubMillisecond},
		{"set session meta sets the given fields and find sessions filters by title", setSessionMeta},
		{"state changes select SessionStateChanged events by session and time, newest first", stateChanges},
		{"find sessions filters by live state and last-seen bounds", findSessionsByStateAndTime},
		{"last model before finds the newest assistant line's model under a seq or time", lastModelBefore},
		{"last model before is per account", lastModelBeforePerAccount},
		{"last model with and without records", lastModelWithAndWithoutRecords},
		{"find sessions filters by account and regexes", findSessionsFilters},
		{"project_slug is derived from git_origin and filters find sessions", projectSlug},
		{"git_origin is stored without a login", originWithoutLogin},
		{"agent is stored only when set and filters find sessions", sessionAgent},
		{"rollout files are kept", rolloutFilesAreKept},
		{"find sessions projects, orders by last_seen and limits", findSessionsOrdering},
		{"find sessions rejects an invalid regex", findSessionsInvalidRegex},
		{"hook event insert stamps nothing extra and copies the input", hookEventInsert},
		{"transcript upsert is keyed by session and seq and preserves created_at", transcriptUpsert},
		{"transcript count and lines are account scoped", transcriptScoping},
		{"transcript lines page by offset and limit, ascending or descending", transcriptPaging},
		{"subagent upsert is keyed by session, subagent and seq", subagentUpsert},
		{"subagent ids and lines are ordered and account scoped", subagentOrdering},
		{"subagent batch upsert is keyed like one line, adds no duplicates when repeated and stores nothing when empty", subagentBatch},
		{"line fields are one unit", lineFieldsAreOneUnit},
		{"line record is hidden", lineRecordIsHidden},
		{"cwd is not stored", lineCwdIsNotStored},
		{"a secret of a line is neither in the line nor in its record", lineRecordHasNoSecret},
		{"originals are read in order", originalsInOrder},
		{"an answer of originals is limited", originalsAreLimited},
		{"an original that is not the text of its line reads as empty", staleOriginalReadsAsEmpty},
		{"originals are hidden", originalsAreHidden},
		{"a line rewritten without its original loses it", originalGoesWithItsLine},
		{"masking twice keeps the first length", maskingTwiceKeepsTheFirstLength},
		{"a secret is in neither copy", secretIsInNeitherCopy},
		{"blob upsert replaces content and preserves created_at", blobUpsert},
		{"blobs are ordered by type and name and account scoped", blobsOrdering},
		{"blobs of one type are that type's only, ordered by name and account scoped", blobsOfType},
		{"bash events filter by regex, session and account, newest first", bashEvents},
		{"bash events reject an invalid regex", bashEventsInvalidRegex},
		{"file events select file events by path, measured or not, newest first", fileEvents},
		{"a Codex apply_patch stored metadata-only gives one file row per file with zero lines", fileEventsCodexPatchMetadataOnly},
		{"error lines select flagged lines by type and session, newest first", errorLines},
		{"search transcripts ranks lines by their indexed words, scoped to the account", searchTranscripts},
		{"usage totals count each message once, by session, model or day", usageTotals},
		{"search vectors ranks by cosine", searchVectorsRanks},
		{"search vectors is per account", searchVectorsPerAccount},
		{"search vectors honours since and session ids", searchVectorsSinceAndSessions},
		{"search vectors ignores lines without or with another model's embedding", searchVectorsOtherModels},
		{"search vectors caps limit at 100", searchVectorsLimitCap},
		{"forget drops vectors", forgetDropsVectors},
		{"activity and error counts bucket lines by the hour they were written", hourlyCountsBoundaries},
		{"hourly aggregates are per account and Until is exclusive", hourlyAggregatesScoping},
		{"errors counted once by action", errorsCountedOnceByAction},
		{"hourly counts leave out lines created before the slack", hourlyCountsReadRecentLinesOnly},
		{"limit buckets keep each hour's maxima and -1 for unknown", limitBuckets},
		{"hourly aggregates of nothing are empty lists", hourlyAggregatesEmpty},
		{"delete sessions forgets the selected sessions and what was captured for them", deleteSessions},
		{"forget before with limit deletes the oldest first and reports more", forgetWithLimit},
		{"forget limit zero keeps today's behaviour", forgetLimitZero},
		{"forget orphans deletes captures without a session record", forgetOrphans},
		{"forget orphans without before is ignored", forgetOrphansWithoutBefore},
		{"purge content forgets lines, blobs and hook content and keeps the sessions", purgeContent},
		{"redacted rule names are stored with lines and blobs", redactedField},
		{"memory events filter by regex, kind, session and account, newest first", memoryEvents},
		{"memory events reject an invalid regex", memoryEventsInvalidRegex},
		{"a memory event with a hash the account already holds is dropped", memoryEventDedup},
		{"memory events filter by project, id and created_at range", memoryByProjectAndRange},
		{"private memory records are hidden unless asked for", memoryPrivateHiddenUnlessAsked},
		{"delete memory removes the account's records by id and by hash", deleteMemoryByIDAndHash},
		{"delete memory leaves another account's records with the same id and hash", deleteMemoryOtherAccountUntouched},
		{"delete memory without an account is ErrNoAccount", deleteMemoryNoAccount},
		{"legacy claude-remember records stay listed", legacyMemoryStillListed},
		{"usage events filter by session, time and account, newest first", limitSamples},
		{"otel events are stored once and filter by session, name, prompt, time and account, newest first", otelEvents},
		{"otel events go with their sessions and their account", otelEventsDeleted},
		{"activities select labelled lines by kind, session and time, newest first", activities},
		{"activities name the folder of the record", activitiesNameTheFolderOfTheRecord},
		{"rejected tool uses select the lines error-flag marked rejected, newest first", rejectedToolUses},
		{"full session joins sub-collections and strips redundant fields", fullSessionShape},
		{"full session joins only the account's documents", fullSessionPerAccount},
		{"full session of a session with nothing else has empty arrays", fullSessionEmpty},
		{"full session is not found for a missing or foreign session", fullSessionNotFound},
		{"full session joins only the lists asked for", fullSessionLists},
		{"the parts of a list are the list", partsAreTheList},
		{"hook event pages follow each other, whatever comes in or goes", hookEventPages},
		{"hook event pages start at an offset", hookEventOffsets},
		{"hook event pages end at a size", hookEventPageSize},
		{"unenriched excludes documents that are enriched or failed", unenrichedSelection},
		{"unenriched since bounds the queue by store time", unenrichedSince},
		{"unenriched after pages through the queue in _id order", unenrichedAfter},
		{"set enrichment writes enrichments.<name> on the matching document", setEnrichment},
		{"set enrichment failure records message and time", setEnrichmentFailure},
		{"set enrichment skipped marks the document and leaves the queue", setEnrichmentSkipped},
		{"requeue skipped returns only that account's skipped documents to the queue", requeueSkipped},
		{"hook event ids by tool use are scoped to the session", hookEventIDsByToolUse},
		{"hook event ids by tool use with an empty session id match across sessions", hookEventIDsAcrossSessions},
		{"hook event ids by tool use are per account", hookEventIDsPerAccount},
		{"hook events without agent_event page by _id", hookEventsWithoutPagesByID},
		{"set hook event field if absent writes once, also concurrently", setHookEventFieldIfAbsentWritesOnce},
		{"hook event field operations refuse other fields", hookEventFieldOperationsRefuseOtherFields},
		{"a malformed agent_event is scanned and repaired", malformedAgentEventIsRepaired},
		{"agent event sessions lists each account's sessions of one agent once", agentEventSessions},
		{"has hook event finds one of the agent's hooks", hasHookEvent},
		{"find sessions caps the limit at 500 and treats a limit of 0 or less as the cap", findSessionsLimitCap},
		{"a limit of 0 or less means no limit on lines, bash events and unenriched", nonPositiveLimitIsUnlimited},
		{"delete account removes only that account's documents", deleteAccount},
		{"agent_event is filled on insert for Claude, Codex and clued records", agentEventDecorator},
		{"a Codex apply_patch keeps agent_event.tool.files in metadata-only capture", agentEventCodexPatchMetadataOnly},
		{"metadata-only capture of a shell call stores no agent_event.tool.command", agentEventMetadataOnlyDropsCommand},
		{"PurgeContent removes agent_event.tool.command", agentEventPurgeDropsCommand},
		{"a secret in agent_event.tool.command is masked", agentEventCommandIsRedacted},
		{caseSessionOwner, sessionOwner},
		{caseLineOwner, lineOwner},
		{caseSubagentOwner, subagentOwner},
		{caseBlobOwner, blobOwner},
		{caseUnwrittenKeys, unwrittenKeys},
		{caseUnownedDocs, unownedDocs},
		{caseFirstWriteRace, firstWriteRace},
		{caseSameAccountRace, sameAccountRace},
		{caseExclusionOwner, exclusionOwner},
		{caseRecordOwner, recordOwner},
		{caseModelOwner, modelOwner},
		{caseActionOwner, actionOwner},
		{caseOriginalOwner, originalOwner},
		{caseOriginalUnwritten, originalUnwritten},
		{caseOriginalDelete, originalDelete},
		{"returned documents are copies", returnedDocsAreCopies},
		{"stored inputs are copies", storedInputsAreCopies},
	}
	ran := map[string]bool{}
	for _, c := range cases {
		if only != nil && !slices.Contains(only, c.name) {
			continue
		}
		ran[c.name] = true
		t.Run(c.name, func(t *testing.T) { runCase(t, c.run, open(t)) })
	}
	for _, name := range only {
		if !ran[name] {
			t.Fatalf("no sessiontest case is named %q", name)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// storeError carries a Store error out of ok to the subtest runner.
type storeError struct{ err error }

// ok unwraps a (value, error) result; an error aborts the subtest.
func ok[V any](v V, err error) V {
	if err != nil {
		panic(storeError{err})
	}
	return v
}

// runCase runs one subtest, turning an error raised by ok into a test failure.
func runCase(t *testing.T, run func(*testing.T, session.Store), s session.Store) {
	defer func() {
		if r := recover(); r != nil {
			se, isStoreErr := r.(storeError)
			if !isStoreErr {
				panic(r)
			}
			t.Fatalf("unexpected error: %v", se.err)
		}
	}()
	run(t, s)
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}

func timeOf(t *testing.T, d session.Doc, key string) time.Time {
	t.Helper()
	v, ok := d[key].(time.Time)
	if !ok {
		t.Fatalf("%s = %#v, want time.Time", key, d[key])
	}
	return v
}

func hasKey(d session.Doc, key string) bool { _, ok := d[key]; return ok }

// docList reads a joined sub-array whichever slice type the adapter produces.
func docList(t *testing.T, d session.Doc, key string) []session.Doc {
	t.Helper()
	switch list := d[key].(type) {
	case []session.Doc:
		return list
	case []any:
		out := make([]session.Doc, len(list))
		for i, item := range list {
			m, ok := item.(map[string]any)
			if d2, isDoc := item.(session.Doc); isDoc {
				m, ok = d2, true
			}
			if !ok {
				t.Fatalf("%s[%d] = %#v, want object", key, i, item)
			}
			out[i] = session.Doc(m)
		}
		return out
	}
	t.Fatalf("%s = %#v, want a list of objects", key, d[key])
	return nil
}

// num normalises any integer or float representation of a number.
func num(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return -1
}

func ints(docs []session.Doc, key string) []int {
	out := make([]int, len(docs))
	for i, d := range docs {
		out[i] = num(d[key])
	}
	return out
}

// strList reads a list of strings whichever slice type the adapter produces.
func strList(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, len(list))
		for i, e := range list {
			out[i], _ = e.(string)
		}
		return out
	}
	return nil
}

// sorted sorts ids in place and returns them.
func sorted(ids []string) []string {
	slices.Sort(ids)
	return ids
}

func sortedKeys(d session.Doc) []string {
	var ks []string
	for k := range d {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func strs(docs []session.Doc, key string) []string {
	out := make([]string, len(docs))
	for i, d := range docs {
		out[i], _ = d.String(key)
	}
	return out
}

// idString renders a document _id the way Store.HookEventIDsByToolUse does.
func idString(id any) string {
	if h, ok := id.(interface{ Hex() string }); ok {
		return h.Hex()
	}
	return fmt.Sprint(id)
}

func sessionUpsert(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", Cwd: "/tmp", ProjectPath: "/p", AccountID: "acc", LastSeen: t0}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", TranscriptPath: "/t.jsonl", GitOrigin: "git@x:y.git", GitBranch: "main", AccountID: "acc", LastSeen: t0.Add(time.Hour)}))

	got := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "cwd kept when later upsert omits it", got["cwd"], "/tmp")
	eq(t, "project_path kept", got["project_path"], "/p")
	eq(t, "transcript_path", got["transcript_path"], "/t.jsonl")
	eq(t, "git_origin", got["git_origin"], "git@x:y.git")
	eq(t, "git_branch", got["git_branch"], "main")
	eq(t, "found git_branch", ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 10}))[0]["git_branch"], "main")
	eq(t, "account_id", got["account_id"], "acc")
	if !timeOf(t, got, "started_at").Equal(t0) {
		t.Errorf("started_at = %v, want first insert time %v", got["started_at"], t0)
	}
	if !timeOf(t, got, "last_seen").Equal(t0.Add(time.Hour)) {
		t.Errorf("last_seen = %v, want %v", got["last_seen"], t0.Add(time.Hour))
	}
	if hasKey(got, "_id") {
		t.Errorf("GetSession returned _id")
	}
}

func sessionHost(t *testing.T, s session.Store) {
	ip := "10.0.0.1"
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0, Host: &session.HostInfo{Hostname: "h", IP: &ip, Username: "u", UID: 501, Platform: "darwin"}}))
	got := ok(s.GetSession(ctx, "acc", "s1"))
	host := got.Map("host")
	if host == nil {
		t.Fatalf("host = %#v, want nested document", got["host"])
	}
	eq(t, "host.hostname", host["hostname"], "h")
	eq(t, "host.platform", host["platform"], "darwin")
	eq(t, "host.ip", host["ip"], "10.0.0.1")

	// FindSessions projects only the host name of the host.
	found := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 10}))
	if len(found) != 1 {
		t.Fatalf("FindSessions = %d sessions, want 1", len(found))
	}
	eq(t, "found host", sortedKeys(found[0].Map("host")), []string{"hostname"})
	eq(t, "found host.hostname", found[0].Map("host")["hostname"], "h")
}

func touchSession(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	later := t0.Add(time.Hour)

	must(t, s.TouchSession(ctx, "other", "s1", later))
	must(t, s.TouchSession(ctx, "acc", "missing", later))
	got := ok(s.GetSession(ctx, "acc", "s1"))
	if !timeOf(t, got, "last_seen").Equal(t0) {
		t.Errorf("last_seen changed by a foreign account: %v", got["last_seen"])
	}
	if _, err := s.GetSession(ctx, "acc", "missing"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("touch created a session: err = %v", err)
	}

	must(t, s.TouchSession(ctx, "acc", "s1", later))
	got = ok(s.GetSession(ctx, "acc", "s1"))
	if !timeOf(t, got, "last_seen").Equal(later) {
		t.Errorf("last_seen = %v, want %v", got["last_seen"], later)
	}
	if !timeOf(t, got, "started_at").Equal(t0) {
		t.Errorf("touch changed started_at: %v", got["started_at"])
	}

	// An event that comes late never moves the time back.
	must(t, s.TouchSession(ctx, "acc", "s1", t0.Add(time.Minute)))
	if got = ok(s.GetSession(ctx, "acc", "s1")); !timeOf(t, got, "last_seen").Equal(later) {
		t.Errorf("last_seen = %v after an older touch, want %v", got["last_seen"], later)
	}
}

// setModelIfNewest is the write of an event that comes late.
func setModelIfNewest(t *testing.T, s session.Store) {
	at := func(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }
	id := ""
	seen := func(sid string) {
		t.Helper()
		id = sid
		must(t, s.UpsertSession(ctx, session.Session{SessionID: id, AccountID: "acc", LastSeen: at(10)}))
	}
	late := func(what, model string, minutes int, previous string, changed bool) {
		t.Helper()
		p, c, err := s.SetModelIfNewest(ctx, "acc", id, model, at(minutes))
		must(t, err)
		eq(t, what, []any{p, c}, []any{previous, changed})
	}
	live := func(what, model string, minutes int, previous string, changed bool) {
		t.Helper()
		p, c, err := s.SetModel(ctx, "acc", id, model, at(minutes))
		must(t, err)
		eq(t, what, []any{p, c}, []any{previous, changed})
	}
	model := func(model string, minutes int) {
		t.Helper()
		got := ok(s.GetSession(ctx, "acc", id))
		eq(t, "model", got["model"], model)
		if !timeOf(t, got, "model_changed_at").Equal(at(minutes)) {
			t.Errorf("model_changed_at = %v, want %v", got["model_changed_at"], at(minutes))
		}
	}

	// Of the late models of a session without one, the newest wins, in
	// whatever order they come.
	seen("s1")
	late("the first model, however old", "claude-a", 1, "", true)
	late("a later one, from before the session was last seen", "claude-b", 5, "claude-a", true)
	late("one from before that", "claude-c", 3, "claude-b", false)
	late("the same model later", "claude-b", 7, "claude-b", false)
	late("one from before it was named again", "claude-c", 6, "claude-b", false)
	model("claude-b", 5)
	timeOf(t, ok(s.GetSession(ctx, "acc", id)), "model_late_at") // a time in every store, remote included

	// A model that was set live stays, unless the event is newer than all.
	live("a live model", "claude-d", 12, "claude-b", true)
	late("one from before the live one", "claude-a", 11, "claude-d", false)
	late("one after it", "claude-e", 13, "claude-d", true)
	model("claude-e", 13)
	late("no model", "", 30, "", false)

	// So does a late model that is named live again.
	seen("s2")
	late("the first model", "claude-a", 1, "", true)
	live("the same model live", "claude-a", 9, "claude-a", false)
	model("claude-a", 1)
	late("a late one after that", "claude-b", 5, "claude-a", false)
	model("claude-a", 1)

	// The session was seen after the event, with the model it has.
	seen("s3")
	live("a live model", "claude-a", 2, "", true)
	late("one from before the session was last seen", "claude-b", 9, "claude-a", false)
	late("one as new as the session", "claude-b", 10, "claude-a", true)

	// A live model that a late event names stays a live one.
	seen("s4")
	live("a live model", "claude-a", 2, "", true)
	late("the same model late", "claude-a", 11, "claude-a", false)
	must(t, s.UpsertSession(ctx, session.Session{SessionID: id, AccountID: "acc", LastSeen: at(20)}))
	late("one from before the session was last seen", "claude-b", 12, "claude-a", false)
	model("claude-a", 2)

	for _, k := range [][2]string{{"other", "s1"}, {"acc", "missing"}} {
		if _, _, err := s.SetModelIfNewest(ctx, k[0], k[1], "claude-c", at(40)); !errors.Is(err, session.ErrNotFound) {
			t.Errorf("session %s of %s: err = %v, want ErrNotFound", k[1], k[0], err)
		}
	}
}

// upsertIfMissing is the write of a session that an event which comes late
// names.
func upsertIfMissing(t *testing.T, s session.Store) {
	in := session.Session{SessionID: "s1", AccountID: "acc", Cwd: "/a", ProjectPath: "/p", LastSeen: t0, IfMissing: true}
	must(t, s.UpsertSession(ctx, in))
	got := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "cwd", got["cwd"], "/a")
	eq(t, "account", got["account_id"], "acc")
	if !timeOf(t, got, "last_seen").Equal(t0) || !timeOf(t, got, "started_at").Equal(t0) {
		t.Errorf("last_seen %v, started_at %v; want %v", got["last_seen"], got["started_at"], t0)
	}
	if _, stored := got["if_missing"]; stored {
		t.Error("if_missing is stored")
	}

	in.Cwd, in.TranscriptPath, in.GitOrigin, in.LastSeen = "/b", "/t", "https://github.com/o/r", t0.Add(-time.Hour)
	must(t, s.UpsertSession(ctx, in))
	in.LastSeen = t0.Add(time.Hour)
	must(t, s.UpsertSession(ctx, in))
	eq(t, "the stored record", ok(s.GetSession(ctx, "acc", "s1")), got)
}

func gitInfoIfMissing(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s2", AccountID: "acc", LastSeen: t0, GitOrigin: "keep", GitBranch: "keep-branch"}))

	must(t, s.SetGitInfoIfMissing(ctx, "acc", "s1", "origin-1", "br"))
	must(t, s.SetGitInfoIfMissing(ctx, "acc", "s2", "origin-2", "other"))
	must(t, s.SetGitInfoIfMissing(ctx, "acc", "absent", "origin-3", "br"))

	s1 := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "s1 git_origin", s1["git_origin"], "origin-1")
	eq(t, "s1 git_branch", s1["git_branch"], "br")
	s2 := ok(s.GetSession(ctx, "acc", "s2"))
	eq(t, "s2 git_origin untouched", s2["git_origin"], "keep")
	eq(t, "s2 git_branch untouched", s2["git_branch"], "keep-branch")
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s4", AccountID: "acc", LastSeen: t0}))
	must(t, s.SetGitInfoIfMissing(ctx, "other", "s4", "origin-5", "br"))
	must(t, s.SetGitInfoIfMissing(ctx, "", "s4", "origin-5", "br"))
	if s4 := ok(s.GetSession(ctx, "acc", "s4")); hasKey(s4, "git_origin") || hasKey(s4, "git_branch") || hasKey(s4, "project_slug") {
		t.Errorf("another account's git info was written: %v", s4)
	}
	if _, err := s.GetSession(ctx, "acc", "absent"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("git info created a session: err = %v", err)
	}

	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s3", AccountID: "acc", LastSeen: t0}))
	must(t, s.SetGitInfoIfMissing(ctx, "acc", "s3", "origin-4", ""))
	s3 := ok(s.GetSession(ctx, "acc", "s3"))
	eq(t, "s3 git_origin", s3["git_origin"], "origin-4")
	if hasKey(s3, "git_branch") {
		t.Errorf("empty branch was written: %#v", s3["git_branch"])
	}
}

func getSessionScoping(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	if _, err := s.GetSession(ctx, "other", "s1"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("foreign account: err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetSession(ctx, "acc", "nope"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("missing session: err = %v, want ErrNotFound", err)
	}
}

func seedSessions(t *testing.T, s session.Store) {
	t.Helper()
	for _, x := range []session.Session{
		{SessionID: "a", AccountID: "acc", ProjectPath: "/work/Alpha", Cwd: "/work/Alpha/sub", GitOrigin: "git@github.com:me/alpha.git", LastSeen: t0.Add(1 * time.Hour)},
		{SessionID: "b", AccountID: "acc", ProjectPath: "/work/beta", Cwd: "/elsewhere/gamma", GitOrigin: "git@github.com:me/beta.git", LastSeen: t0.Add(3 * time.Hour)},
		{SessionID: "c", AccountID: "acc", ProjectPath: "/work/gamma", Cwd: "/work/gamma", LastSeen: t0.Add(2 * time.Hour)},
		{SessionID: "z", AccountID: "other", ProjectPath: "/work/alpha", LastSeen: t0.Add(9 * time.Hour)},
	} {
		must(t, s.UpsertSession(ctx, x))
	}
}

func findSessionsFilters(t *testing.T, s session.Store) {
	seedSessions(t, s)
	find := func(q session.SessionQuery) []string {
		return strs(ok(s.FindSessions(ctx, q)), "session_id")
	}

	eq(t, "account only", find(session.SessionQuery{AccountID: "acc", Limit: 10}), []string{"b", "c", "a"})
	eq(t, "project regex is case-insensitive", find(session.SessionQuery{AccountID: "acc", ProjectPathRe: "alpha", Limit: 10}), []string{"a"})
	eq(t, "git origin regex", find(session.SessionQuery{AccountID: "acc", GitOriginRe: "BETA", Limit: 10}), []string{"b"})
	eq(t, "query matches project_path or cwd", find(session.SessionQuery{AccountID: "acc", QueryRe: "gamma", Limit: 10}), []string{"b", "c"})
	eq(t, "filters combine", find(session.SessionQuery{AccountID: "acc", QueryRe: "gamma", ProjectPathRe: "beta", Limit: 10}), []string{"b"})
	eq(t, "no match", find(session.SessionQuery{AccountID: "acc", ProjectPathRe: "zzz", Limit: 10}), []string{})
}

func setModel(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	previous, changed, err := s.SetModel(ctx, "acc", "s1", "claude-a", t0)
	must(t, err)
	eq(t, "first model", []any{previous, changed}, []any{"", true})
	got := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "model stored", got["model"], "claude-a")
	if !timeOf(t, got, "model_changed_at").Equal(t0) {
		t.Errorf("model_changed_at = %v, want %v", got["model_changed_at"], t0)
	}

	previous, changed, err = s.SetModel(ctx, "acc", "s1", "claude-a", t0.Add(time.Hour))
	must(t, err)
	eq(t, "same model", []any{previous, changed}, []any{"claude-a", false})
	if !timeOf(t, ok(s.GetSession(ctx, "acc", "s1")), "model_changed_at").Equal(t0) {
		t.Error("the same model must not move model_changed_at")
	}

	previous, changed, err = s.SetModel(ctx, "acc", "s1", "claude-b", t0.Add(time.Hour))
	must(t, err)
	eq(t, "changed model", []any{previous, changed}, []any{"claude-a", true})
	got = ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "new model", got["model"], "claude-b")
	if !timeOf(t, got, "model_changed_at").Equal(t0.Add(time.Hour)) {
		t.Errorf("model_changed_at = %v", got["model_changed_at"])
	}

	if _, _, err := s.SetModel(ctx, "other", "s1", "claude-c", t0); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("foreign account: err = %v, want ErrNotFound", err)
	}
	if _, _, err := s.SetModel(ctx, "acc", "missing", "claude-c", t0); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("missing session: err = %v, want ErrNotFound", err)
	}
	previous, changed, err = s.SetModel(ctx, "acc", "s1", "", t0)
	must(t, err)
	eq(t, "empty model is ignored", []any{previous, changed}, []any{"", false})
	eq(t, "model kept", ok(s.GetSession(ctx, "acc", "s1"))["model"], "claude-b")

	found := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 5}))
	eq(t, "find sessions projects the model", found[0]["model"], "claude-b")
}

func setSessionMeta(t *testing.T, s session.Store) {
	seedSessions(t, s)
	must(t, s.SetSessionMeta(ctx, "acc", "a", session.Doc{"title": "Fix the build", "title_kind": "ai", "entrypoint": "cli", "claude_version": "2.1.0"}))
	must(t, s.SetSessionMeta(ctx, "acc", "a", session.Doc{"title": "Release work", "title_kind": "custom", "pr_link": "https://x/pull/1", "worktree": session.Doc{"path": "/w"}}))
	must(t, s.SetSessionMeta(ctx, "acc", "b", session.Doc{"title": "Build the thing", "slug": "sunny", "permission_mode": "plan"}))
	must(t, s.SetSessionMeta(ctx, "acc", "a", nil))
	if err := s.SetSessionMeta(ctx, "other", "a", session.Doc{"title": "x"}); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("foreign account: err = %v, want ErrNotFound", err)
	}
	if err := s.SetSessionMeta(ctx, "acc", "missing", session.Doc{"title": "x"}); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("missing session: err = %v, want ErrNotFound", err)
	}
	a := ok(s.GetSession(ctx, "acc", "a"))
	eq(t, "later fields replace earlier ones", []any{a["title"], a["title_kind"], a["entrypoint"], a["claude_version"], a["pr_link"]}, []any{"Release work", "custom", "cli", "2.1.0", "https://x/pull/1"})
	eq(t, "nested field", a.Map("worktree")["path"], "/w")
	eq(t, "other sessions untouched", ok(s.GetSession(ctx, "acc", "c"))["title"], nil)

	const k1, k2 = "00000000000000a1", "00000000000000a2"
	must(t, s.SetSessionMeta(ctx, "acc", "a", session.Doc{session.LinksField: session.Doc{k1: session.Doc{"kind": "ticket", "id": "ACME-1", "url": "https://x/browse/ACME-1"}}}))
	must(t, s.SetSessionMeta(ctx, "acc", "a", session.Doc{session.LinksField: session.Doc{k1: session.Doc{"kind": "ticket", "source": "prompt"}, k2: session.Doc{"kind": "ticket", "id": "ACME-2"}}}))
	must(t, s.SetSessionMeta(ctx, "acc", "a", session.Doc{session.UserLinksField: session.Doc{k1: session.Doc{"kind": "ticket", "state": "removed"}}}))
	for name, d := range map[string]session.Doc{
		"get":  ok(s.GetSession(ctx, "acc", "a")),
		"find": ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 10}))[2],
	} {
		first, second := d.Map(session.LinksField).Map(k1), d.Map(session.LinksField).Map(k2)
		eq(t, name+": links are merged by attribute", []any{first["id"], first["url"], first["source"], second["id"]}, []any{"ACME-1", "https://x/browse/ACME-1", "prompt", "ACME-2"})
		eq(t, name+": the user's links are apart", []any{d.Map(session.UserLinksField).Map(k1)["state"], first["state"]}, []any{"removed", nil})
	}
	eq(t, "links leave the other fields", ok(s.GetSession(ctx, "acc", "a"))["title"], "Release work")

	found := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", TitleRe: "build", Limit: 10}))
	eq(t, "title filter is a case-insensitive regex", strs(found, "session_id"), []string{"b"})
	eq(t, "projection", []any{found[0]["title"], found[0]["slug"], found[0]["permission_mode"]}, []any{"Build the thing", "sunny", "plan"})
	all := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 10}))
	eq(t, "no title filter", strs(all, "session_id"), []string{"b", "c", "a"})
	eq(t, "pr_link projected", all[2]["pr_link"], "https://x/pull/1")
	if _, err := s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", TitleRe: "(", Limit: 10}); err == nil {
		t.Error("an invalid title regex must be an error")
	}
}

func setLiveState(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	previous, changed, err := s.SetLiveState(ctx, "acc", "s1", "working", "UserPromptSubmit", t0)
	must(t, err)
	eq(t, "first state", []any{previous, changed}, []any{"", true})
	got := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "state stored", []any{got["live_state"], got["live_state_reason"]}, []any{"working", "UserPromptSubmit"})
	if !timeOf(t, got, "live_state_at").Equal(t0) {
		t.Errorf("live_state_at = %v, want %v", got["live_state_at"], t0)
	}

	previous, changed, err = s.SetLiveState(ctx, "acc", "s1", "working", "PreToolUse", t0.Add(time.Minute))
	must(t, err)
	eq(t, "same state", []any{previous, changed}, []any{"working", false})
	got = ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "same state keeps the reason", got["live_state_reason"], "UserPromptSubmit")

	previous, changed, err = s.SetLiveState(ctx, "acc", "s1", "waiting", "Stop", t0.Add(time.Hour))
	must(t, err)
	eq(t, "changed state", []any{previous, changed}, []any{"working", true})
	got = ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "new state", []any{got["live_state"], got["live_state_reason"]}, []any{"waiting", "Stop"})
	if !timeOf(t, got, "live_state_at").Equal(t0.Add(time.Hour)) {
		t.Errorf("live_state_at = %v", got["live_state_at"])
	}

	if _, _, err := s.SetLiveState(ctx, "other", "s1", "ended", "SessionEnd", t0); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("foreign account: err = %v, want ErrNotFound", err)
	}
	if _, _, err := s.SetLiveState(ctx, "acc", "missing", "ended", "SessionEnd", t0); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("missing session: err = %v, want ErrNotFound", err)
	}
	previous, changed, err = s.SetLiveState(ctx, "acc", "s1", "", "x", t0)
	must(t, err)
	eq(t, "empty state is ignored", []any{previous, changed}, []any{"", false})

	found := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 5}))
	eq(t, "find sessions projects the state", []any{found[0]["live_state"], found[0]["live_state_reason"]}, []any{"waiting", "Stop"})
	if !timeOf(t, found[0], "live_state_at").Equal(t0.Add(time.Hour)) {
		t.Errorf("projected live_state_at = %v", found[0]["live_state_at"])
	}
}

func setLiveStateOrder(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	set := func(what, state, reason string, at time.Time, wantPrevious string, wantChanged bool) {
		t.Helper()
		previous, changed, err := s.SetLiveState(ctx, "acc", "s1", state, reason, at)
		must(t, err)
		eq(t, what, []any{previous, changed}, []any{wantPrevious, wantChanged})
	}
	stored := func(what, state, reason string, at time.Time) {
		t.Helper()
		got := ok(s.GetSession(ctx, "acc", "s1"))
		eq(t, what, []any{got["live_state"], got["live_state_reason"]}, []any{state, reason})
		if !timeOf(t, got, "live_state_at").Equal(at) {
			t.Errorf("%s: live_state_at = %v, want %v", what, got["live_state_at"], at)
		}
	}
	set("first state", "waiting", "Stop", t0.Add(2*time.Minute), "", true)
	set("an older write is stale", "working", "PreToolUse", t0.Add(time.Minute), "waiting", false)
	stored("a stale write leaves the newer state", "waiting", "Stop", t0.Add(2*time.Minute))
	set("the same state at the same time is a no-op", "waiting", "Notification:idle_prompt", t0.Add(2*time.Minute), "waiting", false)
	stored("the no-op keeps the reason", "waiting", "Stop", t0.Add(2*time.Minute))
	set("the same state later", "waiting", "PermissionRequest", t0.Add(5*time.Minute), "waiting", false)
	stored("the same state keeps when it was entered", "waiting", "Stop", t0.Add(2*time.Minute))
	set("a write older than the latest same-state write is stale", "working", "PostToolUse", t0.Add(4*time.Minute), "waiting", false)
	stored("still waiting", "waiting", "Stop", t0.Add(2*time.Minute))
	set("another state at the latest write's time applies", "working", "UserPromptSubmit", t0.Add(5*time.Minute), "waiting", true)
	stored("the tie is taken in arrival order", "working", "UserPromptSubmit", t0.Add(5*time.Minute))
	set("a newer state applies", "ended", "SessionEnd", t0.Add(6*time.Minute), "working", true)
	stored("ended", "ended", "SessionEnd", t0.Add(6*time.Minute))
}

func setLiveStateSubMillisecond(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	early, late := t0.Add(200*time.Microsecond), t0.Add(700*time.Microsecond)
	previous, changed, err := s.SetLiveState(ctx, "acc", "s1", "waiting", "PermissionRequest", late)
	must(t, err)
	eq(t, "the later write first", []any{previous, changed}, []any{"", true})
	previous, changed, err = s.SetLiveState(ctx, "acc", "s1", "working", "PreToolUse", early)
	must(t, err)
	eq(t, "an earlier write in the same millisecond is stale", []any{previous, changed}, []any{"waiting", false})
	got := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "the later write's state stays", []any{got["live_state"], got["live_state_reason"]}, []any{"waiting", "PermissionRequest"})
	previous, changed, err = s.SetLiveState(ctx, "acc", "s1", "working", "PostToolUse", t0.Add(900*time.Microsecond))
	must(t, err)
	eq(t, "a later write in the same millisecond applies", []any{previous, changed}, []any{"waiting", true})
	got = ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "working", []any{got["live_state"], got["live_state_reason"]}, []any{"working", "PostToolUse"})
	timeOf(t, got, "live_state_seen_at") // a time in every store, remote included
	if _, present := got["live_state_seen_ns"]; present {
		t.Error("live_state_seen_ns is the store's ordering key and is not returned")
	}
}

func setLiveStateConcurrent(t *testing.T, s session.Store) {
	for i := range 20 {
		sid := fmt.Sprintf("c%d", i)
		must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: "acc", LastSeen: t0}))
		early, late := t0.Add(time.Minute), t0.Add(2*time.Minute)
		var wg sync.WaitGroup
		start := make(chan struct{})
		var lateChanged bool
		var lateErr, earlyErr error
		wg.Go(func() {
			<-start
			_, lateChanged, lateErr = s.SetLiveState(ctx, "acc", sid, "waiting", "PermissionRequest", late)
		})
		wg.Go(func() {
			<-start
			_, _, earlyErr = s.SetLiveState(ctx, "acc", sid, "working", "PreToolUse", early)
		})
		close(start)
		wg.Wait()
		must(t, lateErr)
		must(t, earlyErr)
		got := ok(s.GetSession(ctx, "acc", sid))
		eq(t, sid+": the later write's state", []any{got["live_state"], got["live_state_reason"]}, []any{"waiting", "PermissionRequest"})
		eq(t, sid+": the later write always changes the state", lateChanged, true)
	}
}

func stateChanges(t *testing.T, s session.Store) {
	change := func(sid, acc, from, to string, at time.Time) session.Doc {
		return session.Doc{"session_id": sid, "account_id": acc, "hook_event_name": session.StateChangedEventName, "from": from, "to": to, "reason": "Stop", "at": at, "created_at": at}
	}
	for _, ev := range []session.Doc{
		change("s1", "acc", "", "working", t0),
		change("s1", "acc", "working", "waiting", t0.Add(time.Minute)),
		change("s2", "acc", "", "working", t0.Add(2*time.Minute)),
		change("s3", "other", "", "working", t0.Add(3*time.Minute)),
		{"session_id": "s1", "account_id": "acc", "hook_event_name": "Stop", "created_at": t0.Add(4 * time.Minute)},
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	tos := func(q session.ActivityQuery) []string {
		var out []string
		for _, d := range ok(s.StateChanges(ctx, q)) {
			sid, _ := d.String("session_id")
			to, _ := d.String("to")
			out = append(out, sid+"/"+to)
		}
		return out
	}
	eq(t, "own account's changes, newest first", tos(session.ActivityQuery{AccountID: "acc", Limit: 10}), []string{"s2/working", "s1/waiting", "s1/working"})
	eq(t, "session scoping", tos(session.ActivityQuery{AccountID: "acc", SessionIDs: []string{"s1"}, Limit: 10}), []string{"s1/waiting", "s1/working"})
	eq(t, "since and limit", tos(session.ActivityQuery{AccountID: "acc", Since: t0.Add(time.Minute), Limit: 1}), []string{"s2/working"})
	got := ok(s.StateChanges(ctx, session.ActivityQuery{AccountID: "acc", SessionIDs: []string{"s1"}, Limit: 1}))[0]
	eq(t, "projection", sortedKeys(got), []string{"at", "created_at", "from", "reason", "session_id", "to"})
	eq(t, "from", got["from"], "working")
	if !timeOf(t, got, "at").Equal(t0.Add(time.Minute)) {
		t.Errorf("at = %v", got["at"])
	}
}

func findSessionsByStateAndTime(t *testing.T, s session.Store) {
	seedSessions(t, s) // a: t0+1h, b: t0+3h, c: t0+2h
	_, _, err := s.SetLiveState(ctx, "acc", "a", "waiting", "Stop", t0)
	must(t, err)
	_, _, err = s.SetLiveState(ctx, "acc", "b", "working", "PreToolUse", t0)
	must(t, err)
	find := func(q session.SessionQuery) []string {
		q.AccountID, q.Limit = "acc", 10
		return strs(ok(s.FindSessions(ctx, q)), "session_id")
	}
	eq(t, "one state", find(session.SessionQuery{LiveStates: []string{"waiting"}}), []string{"a"})
	eq(t, "several states", find(session.SessionQuery{LiveStates: []string{"waiting", "working"}}), []string{"b", "a"})
	eq(t, "a state no session has", find(session.SessionQuery{LiveStates: []string{"ended"}}), []string{})
	eq(t, "last seen from (inclusive)", find(session.SessionQuery{LastSeenFrom: t0.Add(2 * time.Hour)}), []string{"b", "c"})
	eq(t, "last seen before (exclusive)", find(session.SessionQuery{LastSeenBefore: t0.Add(2 * time.Hour)}), []string{"a"})
	eq(t, "both bounds", find(session.SessionQuery{LastSeenFrom: t0.Add(time.Hour), LastSeenBefore: t0.Add(3 * time.Hour)}), []string{"c", "a"})
	eq(t, "bounds with a state", find(session.SessionQuery{LiveStates: []string{"working"}, LastSeenBefore: t0.Add(2 * time.Hour)}), []string{})
}

func lastModelBefore(t *testing.T, s session.Store) {
	assistant := func(sid string, seq int, model string) session.TranscriptLine {
		return assistantLine("acc", sid, seq, model)
	}
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "user", "acc"), assistant("s1", 1, "claude-a"), assistant("s1", 2, session.SyntheticModel)}))
	time.Sleep(5 * time.Millisecond)
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{assistant("s1", 3, "claude-b"), assistant("s2", 0, "claude-z")}))
	model := func(sid string, seq int, at time.Time) string {
		return ok(s.LastModelBefore(ctx, "acc", sid, seq, at))
	}
	eq(t, "newest model of the session", model("s1", -1, time.Time{}), "claude-b")
	eq(t, "below a seq, skipping synthetic lines", model("s1", 3, time.Time{}), "claude-a")
	eq(t, "no assistant line below", model("s1", 1, time.Time{}), "")
	eq(t, "unknown session", model("zzz", -1, time.Time{}), "")
	first := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1", Limit: 2}))
	at := timeOf(t, first[1], "created_at")
	eq(t, "not after a time", model("s1", -1, at), "claude-a")
	eq(t, "before the first line", model("s1", -1, at.Add(-time.Second)), "")
}

// assistantLine is an assistant transcript line of the account naming model.
func assistantLine(account, sid string, seq int, model string) session.TranscriptLine {
	return session.TranscriptLine{SessionID: sid, Seq: seq, AccountID: account,
		Line: map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "model": model}}}
}

// lastModelBeforePerAccount: an account gets no model of another account's
// line, even in the same session, and a line stored without an account is
// found only by the empty account.
func lastModelBeforePerAccount(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		assistantLine("acc", "s1", 0, "claude-acc"),
		assistantLine("", "s1", 1, "claude-none"),
		assistantLine("other", "s1", 2, "claude-other"),
		assistantLine("other", "s2", 0, "claude-other-2"),
	}))
	for _, c := range []struct {
		name, account, sid string
		seq                int
		want               string
	}{
		{"the account's own line, though others' are newer", "acc", "s1", -1, "claude-acc"},
		{"nothing of a session only the other account has", "acc", "s2", -1, ""},
		{"the other account's own line", "other", "s1", -1, "claude-other"},
		{"nothing below a seq when only others' lines are", "other", "s1", 2, ""},
		{"nothing for an account without lines", "third", "s1", -1, ""},
		{"the empty account finds only the line without an account", "", "s1", -1, "claude-none"},
		{"the empty account does not find an account's session", "", "s2", -1, ""},
	} {
		eq(t, c.name, ok(s.LastModelBefore(ctx, c.account, c.sid, c.seq, time.Time{})), c.want)
		eq(t, c.name+", with a time", ok(s.LastModelBefore(ctx, c.account, c.sid, c.seq, time.Now().Add(time.Minute))), c.want)
	}
}

func findSessionsOrdering(t *testing.T, s session.Store) {
	seedSessions(t, s)
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "a", AccountID: "acc", TranscriptPath: "/t", LastSeen: t0.Add(1 * time.Hour)}))

	got := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 2}))
	eq(t, "newest first, limited", strs(got, "session_id"), []string{"b", "c"})

	keys := sortedKeys
	eq(t, "projection of a full session", keys(got[0]), []string{"cwd", "git_origin", "last_seen", "project_path", "project_slug", "session_id", "started_at"})

	all := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 10}))
	eq(t, "projection omits absent fields and transcript_path", keys(all[1]), []string{"cwd", "last_seen", "project_path", "session_id", "started_at"})
}

// The address can come from an older client or an import, which send it as git
// gave it.
func originWithoutLogin(t *testing.T, s session.Store) {
	for id, c := range map[string]struct{ origin, want string }{
		"o1": {"https://me:secret@github.com/me/alpha.git", "https://github.com/me/alpha.git"},
		"o2": {"https://me:se%cret@github.com/me/alpha", "https://github.com/me/alpha"},
		"o3": {"git@github.com:me/alpha.git", "git@github.com:me/alpha.git"},
	} {
		later := id + "-later"
		must(t, s.UpsertSession(ctx, session.Session{SessionID: id, AccountID: "acc", GitOrigin: c.origin, LastSeen: t0}))
		must(t, s.UpsertSession(ctx, session.Session{SessionID: later, AccountID: "acc", LastSeen: t0}))
		must(t, s.SetGitInfoIfMissing(ctx, "acc", later, c.origin, "main"))
		for _, id := range []string{id, later} {
			d := ok(s.GetSession(ctx, "acc", id))
			eq(t, "git_origin", d["git_origin"], c.want)
			eq(t, "project_slug", d["project_slug"], "github.com__me__alpha")
		}
	}
}

func projectSlug(t *testing.T, s session.Store) {
	seedSessions(t, s)
	a := ok(s.GetSession(ctx, "acc", "a"))
	eq(t, "slug derived from git_origin", a["project_slug"], "github.com__me__alpha")
	if c := ok(s.GetSession(ctx, "acc", "c")); hasKey(c, "project_slug") {
		t.Errorf("a session without git_origin has a project_slug: %v", c["project_slug"])
	}
	// An explicit slug wins; git info set later derives one too.
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "d", AccountID: "acc", GitOrigin: "https://github.com/me/alpha", ProjectSlug: "team__alpha", LastSeen: t0}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "e", AccountID: "acc", LastSeen: t0.Add(4 * time.Hour)}))
	must(t, s.SetGitInfoIfMissing(ctx, "acc", "e", "git@github.com:Me/Alpha.git", ""))
	eq(t, "explicit slug", ok(s.GetSession(ctx, "acc", "d"))["project_slug"], "team__alpha")
	eq(t, "slug from git info", ok(s.GetSession(ctx, "acc", "e"))["project_slug"], "github.com__me__alpha")

	find := func(q session.SessionQuery) []string {
		return strs(ok(s.FindSessions(ctx, q)), "session_id")
	}
	eq(t, "one slug", find(session.SessionQuery{AccountID: "acc", ProjectSlugs: []string{"github.com__me__alpha"}}), []string{"e", "a"})
	eq(t, "several slugs", find(session.SessionQuery{AccountID: "acc", ProjectSlugs: []string{"github.com__me__beta", "team__alpha"}}), []string{"b", "d"})
	eq(t, "scoped to the account", find(session.SessionQuery{AccountID: "other", ProjectSlugs: []string{"github.com__me__alpha"}}), []string{})
	got := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", ProjectSlugs: []string{"github.com__me__beta"}}))
	eq(t, "find projects the slug", got[0]["project_slug"], "github.com__me__beta")
}

func sessionAgent(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "cc", AccountID: "acc", LastSeen: t0.Add(1 * time.Hour)}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "cx", AccountID: "acc", Agent: session.AgentCodex, LastSeen: t0.Add(2 * time.Hour)}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "ex", AccountID: "acc", Agent: session.AgentClaudeCode, LastSeen: t0.Add(3 * time.Hour)}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "zz", AccountID: "other", Agent: session.AgentCodex, LastSeen: t0.Add(4 * time.Hour)}))

	// A session upserted without an agent keeps no agent key: the stored and
	// returned documents are what Claude Code's always were.
	stored := ok(s.GetSession(ctx, "acc", "cc"))
	if hasKey(stored, "agent") {
		t.Errorf("a session without an agent has an agent key: %v", stored["agent"])
	}
	raw, err := json.Marshal(stored)
	must(t, err)
	if strings.Contains(string(raw), `"agent"`) {
		t.Errorf("the session's JSON has an agent key: %s", raw)
	}
	var back session.Session
	must(t, json.Unmarshal(raw, &back))
	eq(t, "no agent is not filled in", back.Agent, "")
	eq(t, "AgentName of no agent", back.AgentName(), session.AgentClaudeCode)
	raw, err = json.Marshal(back)
	must(t, err)
	if strings.Contains(string(raw), `"agent"`) {
		t.Errorf("a Session without an agent marshals an agent key: %s", raw)
	}
	eq(t, "agent is stored when set", ok(s.GetSession(ctx, "acc", "cx"))["agent"], "codex")

	find := func(agents ...string) []string {
		return strs(ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Agents: agents})), "session_id")
	}
	eq(t, "no filter returns all", find(), []string{"ex", "cx", "cc"})
	eq(t, "codex", find("codex"), []string{"cx"})
	eq(t, "claude-code matches no agent and an explicit one", find("claude-code"), []string{"ex", "cc"})
	eq(t, "both", find("codex", "claude-code"), []string{"ex", "cx", "cc"})
	eq(t, "unknown agent", find("other-agent"), []string{})
	got := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Agents: []string{"codex"}}))
	eq(t, "find projects the agent", got[0]["agent"], "codex")
	if hasKey(ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Agents: []string{"claude-code"}}))[1], "agent") {
		t.Errorf("find projects an agent key for a session without one")
	}

	// A later hook event upserts the session without an agent: the stored one
	// stays.
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "cx", AccountID: "acc", LastSeen: t0.Add(5 * time.Hour)}))
	eq(t, "a re-upsert without an agent keeps it", ok(s.GetSession(ctx, "acc", "cx"))["agent"], "codex")
	eq(t, "and the filter still finds it", find("codex"), []string{"cx"})

	// An empty name is not an agent: it matches nothing, not the sessions
	// without one.
	eq(t, "an empty agent name matches nothing", find(""), []string{})

	// A Codex session's project_path comes from its first hook event; a
	// later upsert without one (or without an agent) keeps both.
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "cx", AccountID: "acc", Agent: session.AgentCodex, ProjectPath: "/p/cx", LastSeen: t0.Add(6 * time.Hour)}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "cx", AccountID: "acc", Cwd: "/elsewhere", LastSeen: t0.Add(7 * time.Hour)}))
	cx := ok(s.GetSession(ctx, "acc", "cx"))
	eq(t, "a re-upsert without a project_path keeps it", cx["project_path"], "/p/cx")
	eq(t, "and keeps the agent", cx["agent"], "codex")
	eq(t, "codex still finds it", find("codex"), []string{"cx"})
}

func findSessionsInvalidRegex(t *testing.T, s session.Store) {
	seedSessions(t, s)
	for _, q := range []session.SessionQuery{
		{AccountID: "acc", ProjectPathRe: "(", Limit: 5},
		{AccountID: "acc", GitOriginRe: "(", Limit: 5},
		{AccountID: "acc", QueryRe: "(", Limit: 5},
	} {
		if _, err := s.FindSessions(ctx, q); err == nil {
			t.Errorf("FindSessions(%+v) accepted an invalid regex", q)
		}
	}
}

func hookEventInsert(t *testing.T, s session.Store) {
	ev := session.Doc{"session_id": "s1", "type": "PreToolUse", "tool_input": session.Doc{"command": "ls"}}
	must(t, s.InsertHookEvent(ctx, ev))
	ev["type"] = "mutated"
	ev.Map("tool_input")["command"] = "mutated"

	docs := ok(s.Unenriched(ctx, "hook_events", "probe", 10))
	if len(docs) != 1 {
		t.Fatalf("hook_events holds %d documents, want 1", len(docs))
	}
	got := docs[0]
	if !hasKey(got, "_id") {
		t.Errorf("stored hook event has no _id")
	}
	eq(t, "stored fields (nothing stamped)", sortedKeys(got), []string{"_id", "session_id", "tool_input", "type"})
	eq(t, "type (input copied)", got["type"], "PreToolUse")
	eq(t, "tool_input.command (input copied)", got.ToolInput()["command"], "ls")
}

func tl(sid string, seq int, typ, acc string) session.TranscriptLine {
	return session.TranscriptLine{SessionID: sid, Seq: seq, Line: map[string]any{"type": typ}, AccountID: acc}
}

func transcriptUpsert(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "human", "acc"), tl("s1", 1, "assistant", "acc")}))
	first := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))
	created := timeOf(t, first[0], "created_at")

	time.Sleep(5 * time.Millisecond)
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "system", "acc")}))

	if n := ok(s.CountTranscriptLines(ctx, "acc", "s1")); n != 2 {
		t.Errorf("count after re-upsert = %d, want 2", n)
	}
	got := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))
	if !timeOf(t, got[0], "created_at").Equal(created) {
		t.Errorf("created_at overwritten: %v, want %v", got[0]["created_at"], created)
	}
	eq(t, "line replaced", got[0].Line()["type"], "system")
	eq(t, "other line untouched", got[1].Line()["type"], "assistant")

	host := &session.HostInfo{Hostname: "h"}
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s2", Seq: 0, Line: map[string]any{}, AccountID: "acc", Host: host}}))
	h := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s2"}))
	eq(t, "host stored", h[0].Map("host")["hostname"], "h")
	eq(t, "session_id stored", h[0]["session_id"], "s2")
	eq(t, "seq stored", num(h[0]["seq"]), 0)
	eq(t, "account_id stored", h[0]["account_id"], "acc")
}

func transcriptScoping(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc"), tl("s1", 1, "b", "acc"), tl("s2", 0, "c", "acc")}))

	eq(t, "count", ok(s.CountTranscriptLines(ctx, "acc", "s1")), 2)
	eq(t, "count for a foreign account", ok(s.CountTranscriptLines(ctx, "other", "s1")), 0)
	eq(t, "count for a missing session", ok(s.CountTranscriptLines(ctx, "acc", "none")), 0)

	foreign := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "other", SessionID: "s1"}))
	eq(t, "lines for a foreign account", len(foreign), 0)
	unfiltered := ok(s.TranscriptLines(ctx, session.LineQuery{SessionID: "s1"}))
	eq(t, "empty account means no account filter", ints(unfiltered, "seq"), []int{0, 1})
}

func transcriptPaging(t *testing.T, s session.Store) {
	var lines []session.TranscriptLine
	for _, seq := range []int{4, 0, 3, 1, 2} { // inserted out of order
		lines = append(lines, tl("s1", seq, fmt.Sprint("t", seq), "acc"))
	}
	must(t, s.UpsertTranscriptLines(ctx, lines))
	q := func(offset, limit int, desc bool) []session.Doc {
		return ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1", Offset: offset, Limit: limit, Descending: desc}))
	}

	all := q(0, 10, false)
	eq(t, "ascending", ints(all, "seq"), []int{0, 1, 2, 3, 4})
	if hasKey(all[0], "_id") {
		t.Errorf("TranscriptLines returned _id")
	}
	eq(t, "offset and limit", ints(q(1, 2, false), "seq"), []int{1, 2})
	eq(t, "offset past the end", ints(q(9, 2, false), "seq"), []int{})
	eq(t, "descending", ints(q(0, 3, true), "seq"), []int{4, 3, 2})
	eq(t, "descending with offset", ints(q(1, 2, true), "seq"), []int{3, 2})
}

func sub(sid, agent string, seq int, acc string) session.SubagentLine {
	return session.SubagentLine{SessionID: sid, SubagentID: agent, Seq: seq, Line: map[string]any{"type": "user"}, AccountID: acc}
}

func subagentUpsert(t *testing.T, s session.Store) {
	must(t, s.UpsertSubagentLine(ctx, sub("s1", "agent-abc", 0, "acc")))
	first := ok(s.SubagentLines(ctx, "acc", "s1", "agent-abc"))
	created := timeOf(t, first[0], "created_at")

	time.Sleep(5 * time.Millisecond)
	again := sub("s1", "agent-abc", 0, "acc")
	again.Line = map[string]any{"type": "assistant"}
	must(t, s.UpsertSubagentLine(ctx, again))

	got := ok(s.SubagentLines(ctx, "acc", "s1", "agent-abc"))
	eq(t, "one line per key", len(got), 1)
	if !timeOf(t, got[0], "created_at").Equal(created) {
		t.Errorf("created_at overwritten: %v, want %v", got[0]["created_at"], created)
	}
	eq(t, "line replaced", got[0].Line()["type"], "assistant")
	if hasKey(got[0], "_id") {
		t.Errorf("SubagentLines returned _id")
	}
}

func subagentOrdering(t *testing.T, s session.Store) {
	for _, l := range []session.SubagentLine{
		sub("s1", "agent-b", 1, "acc"), sub("s1", "agent-b", 0, "acc"),
		sub("s1", "agent-a", 0, "acc"), sub("s2", "agent-z", 0, "acc"),
		sub("s1", "agent-foreign", 0, "other"),
	} {
		must(t, s.UpsertSubagentLine(ctx, l))
	}
	eq(t, "ids sorted and distinct", ok(s.SubagentIDs(ctx, "acc", "s1")), []string{"agent-a", "agent-b"})
	eq(t, "ids for a foreign account", ok(s.SubagentIDs(ctx, "nobody", "s1")), []string{})
	eq(t, "lines ordered by seq", ints(ok(s.SubagentLines(ctx, "acc", "s1", "agent-b")), "seq"), []int{0, 1})
	eq(t, "lines for a foreign account", len(ok(s.SubagentLines(ctx, "other", "s1", "agent-b"))), 0)
}

func subagentBatch(t *testing.T, s session.Store) {
	must(t, s.UpsertSubagentLines(ctx, nil))
	must(t, s.UpsertSubagentLines(ctx, []session.SubagentLine{}))
	eq(t, "an empty batch stores nothing", ok(s.SubagentIDs(ctx, "acc", "s1")), []string{})

	host := &session.HostInfo{Hostname: "h"}
	batch := []session.SubagentLine{sub("s1", "agent-a", 1, "acc"), sub("s1", "agent-a", 0, "acc"), sub("s1", "agent-b", 0, "acc")}
	batch[0].Line = map[string]any{"type": "assistant"}
	batch[0].Redacted = []string{"jwt"}
	batch[2].Host = host
	must(t, s.UpsertSubagentLines(ctx, batch))
	first := ok(s.SubagentLines(ctx, "acc", "s1", "agent-a"))
	created := timeOf(t, first[0], "created_at")

	time.Sleep(5 * time.Millisecond)
	must(t, s.UpsertSubagentLines(ctx, batch))

	eq(t, "ids", ok(s.SubagentIDs(ctx, "acc", "s1")), []string{"agent-a", "agent-b"})
	a := ok(s.SubagentLines(ctx, "acc", "s1", "agent-a"))
	eq(t, "one line per key after a repeated batch", ints(a, "seq"), []int{0, 1})
	if !timeOf(t, a[0], "created_at").Equal(created) {
		t.Errorf("created_at overwritten: %v, want %v", a[0]["created_at"], created)
	}
	eq(t, "line kept", a[1].Line()["type"], "assistant")
	eq(t, "redacted kept", strList(a[1]["redacted"]), []string{"jwt"})
	eq(t, "clean line has no redacted field", hasKey(a[0], "redacted"), false)
	b := ok(s.SubagentLines(ctx, "acc", "s1", "agent-b"))
	eq(t, "agent-b lines", ints(b, "seq"), []int{0})
	eq(t, "host stored", b[0].Map("host")["hostname"], "h")
	if hasKey(a[0], "_id") {
		t.Errorf("SubagentLines returned _id")
	}
	eq(t, "foreign account sees nothing", ok(s.SubagentIDs(ctx, "other", "s1")), []string{})
}

func blob(sid, typ, name, content, acc string) session.Blob {
	return session.Blob{SessionID: sid, BlobType: typ, Name: name, Content: content, Encoding: "utf8", AccountID: acc}
}

func blobUpsert(t *testing.T, s session.Store) {
	must(t, s.UpsertBlob(ctx, blob("s1", "tool-result", "abc.txt", "first", "acc")))
	first := ok(s.Blobs(ctx, "acc", "s1"))
	created := timeOf(t, first[0], "created_at")

	time.Sleep(5 * time.Millisecond)
	must(t, s.UpsertBlob(ctx, blob("s1", "tool-result", "abc.txt", "second", "acc")))

	got := ok(s.Blobs(ctx, "acc", "s1"))
	eq(t, "one blob per key", len(got), 1)
	eq(t, "content replaced", got[0]["content"], "second")
	eq(t, "encoding", got[0]["encoding"], "utf8")
	if !timeOf(t, got[0], "created_at").Equal(created) {
		t.Errorf("created_at overwritten: %v, want %v", got[0]["created_at"], created)
	}
	if hasKey(got[0], "_id") {
		t.Errorf("Blobs returned _id")
	}
}

func blobsOrdering(t *testing.T, s session.Store) {
	for _, b := range []session.Blob{
		blob("s1", "tool-result", "b.txt", "1", "acc"), blob("s1", "file-history", "z", "2", "acc"),
		blob("s1", "tool-result", "a.txt", "3", "acc"), blob("s2", "tool-result", "x", "4", "acc"),
		blob("s1", "tool-result", "foreign", "5", "other"),
	} {
		must(t, s.UpsertBlob(ctx, b))
	}
	got := ok(s.Blobs(ctx, "acc", "s1"))
	eq(t, "ordered by blob_type then name", strs(got, "name"), []string{"z", "a.txt", "b.txt"})
	eq(t, "blobs for a foreign account", len(ok(s.Blobs(ctx, "nobody", "s1"))), 0)
}

func blobsOfType(t *testing.T, s session.Store) {
	for _, b := range []session.Blob{
		blob("s1", "subagent-meta", "agent-b.meta.json", "{}", "acc"), blob("s1", "file-history", "z", "2", "acc"),
		blob("s1", "subagent-meta", "agent-a.meta.json", "{}", "acc"), blob("s1", "tool-result", "a.txt", "3", "acc"),
		blob("s2", "subagent-meta", "agent-c.meta.json", "{}", "acc"),
		blob("s1", "subagent-meta", "agent-foreign.meta.json", "{}", "other"),
	} {
		must(t, s.UpsertBlob(ctx, b))
	}
	got := ok(s.BlobsOfType(ctx, "acc", "s1", "subagent-meta"))
	eq(t, "only the type asked for, ordered by name", strs(got, "name"), []string{"agent-a.meta.json", "agent-b.meta.json"})
	eq(t, "content returned", got[0]["content"], "{}")
	if hasKey(got[0], "_id") {
		t.Errorf("BlobsOfType returned _id")
	}
	eq(t, "another type", strs(ok(s.BlobsOfType(ctx, "acc", "s1", "file-history")), "name"), []string{"z"})
	eq(t, "the other account's blobs", strs(ok(s.BlobsOfType(ctx, "other", "s1", "subagent-meta")), "name"), []string{"agent-foreign.meta.json"})
	eq(t, "an account with none", len(ok(s.BlobsOfType(ctx, "nobody", "s1", "subagent-meta"))), 0)
	eq(t, "an unknown type", len(ok(s.BlobsOfType(ctx, "acc", "s1", "no-such-type"))), 0)
	eq(t, "Blobs still returns every type", len(ok(s.Blobs(ctx, "acc", "s1"))), 4)
}

func bash(sid, acc, cmd string, at time.Time) session.Doc {
	d := session.Doc{"session_id": sid, "account_id": acc, "tool_name": "Bash", "tool_input": session.Doc{"command": cmd}, "created_at": at, "extra": "x"}
	d["agent_event"] = agentEvent("claude-code", "tool.pre", "Bash", "shell", "toolu-"+sid+cmd, map[string]any{"command": cmd})
	return d
}

// agentEvent is a stored agent_event projection (v 1) of a tool event; extra
// is merged into tool (command, files).
func agentEvent(agent, kind, tool, toolKind, callID string, extra map[string]any) map[string]any {
	t := map[string]any{"name": tool, "kind": toolKind, "call_id": callID}
	for k, v := range extra {
		t[k] = v
	}
	return map[string]any{"v": 1, "agent": agent, "kind": kind, "tool": t}
}

// fileOp is one entry of agent_event.tool.files.
func fileOp(path, op string) any { return map[string]any{"path": path, "op": op} }

func bashEvents(t *testing.T, s session.Store) {
	codex := session.Doc{"session_id": "s2", "account_id": "acc", "tool_name": "shell", "clued_agent": "codex", "created_at": t0.Add(90 * time.Second),
		"agent_event": agentEvent("codex", "tool.pre", "shell", "shell", "call-1", map[string]any{"command": "git diff --stat"})}
	for _, ev := range []session.Doc{
		bash("s1", "acc", "git push origin", t0),
		bash("s1", "acc", "ls -la", t0.Add(time.Minute)),
		codex,
		bash("s2", "acc", "GIT status", t0.Add(2*time.Minute)),
		bash("s3", "other", "git log", t0.Add(3*time.Minute)),
		// Not shell events, whatever their name or tool_input: a file tool, a Bash-named event whose projection says
		// otherwise, a shell event without a command, and one without a projection at all.
		{"session_id": "s1", "account_id": "acc", "tool_name": "Read", "tool_input": session.Doc{"command": "git"}, "created_at": t0,
			"agent_event": agentEvent("claude-code", "tool.pre", "Read", "file", "r1", map[string]any{"command": "git read"})},
		{"session_id": "s1", "account_id": "acc", "tool_name": "Bash", "tool_input": session.Doc{"command": "git named"}, "created_at": t0,
			"agent_event": agentEvent("claude-code", "tool.pre", "Bash", "other", "r2", map[string]any{"command": "git named"})},
		{"session_id": "s1", "account_id": "acc", "tool_name": "Bash", "tool_input": session.Doc{"command": 7}, "created_at": t0,
			"agent_event": agentEvent("claude-code", "tool.pre", "Bash", "shell", "r3", nil)},
		{"session_id": "s1", "account_id": "acc", "tool_name": "Bash", "tool_input": session.Doc{"command": "git raw"}, "created_at": t0},
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	cmds := func(q session.CommandQuery) []string {
		var out []string
		for _, d := range ok(s.BashEvents(ctx, q)) {
			out = append(out, d.Command)
		}
		return out
	}

	eq(t, "regex is case-insensitive, newest first, own account and shell events only, Claude Code and Codex alike",
		cmds(session.CommandQuery{AccountID: "acc", PatternRe: "git", Limit: 10}), []string{"GIT status", "git diff --stat", "git push origin"})
	eq(t, "session scoping", cmds(session.CommandQuery{AccountID: "acc", PatternRe: "git", SessionIDs: []string{"s1"}, Limit: 10}), []string{"git push origin"})
	eq(t, "limit", cmds(session.CommandQuery{AccountID: "acc", PatternRe: ".", Limit: 1}), []string{"GIT status"})
	eq(t, "no match", cmds(session.CommandQuery{AccountID: "acc", PatternRe: "zzz", Limit: 10}), []string(nil))

	got := ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "acc", PatternRe: "diff", Limit: 10}))
	eq(t, "a Codex shell event", got, []session.CommandRow{{SessionID: "s2", Agent: "codex", CallID: "call-1", Command: "git diff --stat", CreatedAt: t0.Add(90 * time.Second)}})
	got = ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "acc", PatternRe: "ls", Limit: 10}))
	eq(t, "a Claude Code Bash event", got, []session.CommandRow{{SessionID: "s1", Agent: "claude-code", CallID: "toolu-s1ls -la", Command: "ls -la", CreatedAt: t0.Add(time.Minute)}})
}

func bashEventsInvalidRegex(t *testing.T, s session.Store) {
	if _, err := s.BashEvents(ctx, session.CommandQuery{AccountID: "acc", PatternRe: "(", Limit: 5}); err == nil {
		t.Errorf("BashEvents accepted an invalid regex")
	}
}

func fullSessionShape(t *testing.T, s session.Store) {
	const sid = "view-test-session"
	host := &session.HostInfo{Hostname: "h"}
	must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, Cwd: "/tmp", AccountID: "acc", Host: host, LastSeen: t0}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "other-session", AccountID: "acc", LastSeen: t0}))
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		{SessionID: sid, Seq: 1, Line: map[string]any{"type": "human"}, AccountID: "acc", Host: host},
		{SessionID: sid, Seq: 0, Line: map[string]any{"type": "system"}, AccountID: "acc", Host: host},
		{SessionID: "other-session", Seq: 0, Line: map[string]any{}, AccountID: "acc"},
	}))
	must(t, s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: sid, SubagentID: "agent-y", Seq: 0, Line: map[string]any{}, AccountID: "acc", Host: host}))
	must(t, s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: sid, SubagentID: "agent-x", Seq: 1, Line: map[string]any{}, AccountID: "acc", Host: host}))
	must(t, s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: sid, SubagentID: "agent-x", Seq: 0, Line: map[string]any{}, AccountID: "acc", Host: host}))
	must(t, s.UpsertBlob(ctx, blob(sid, "tool-result", "out.txt", "secret", "acc")))
	must(t, s.UpsertBlob(ctx, blob(sid, "file-history", "h", "secret", "acc")))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": sid, "hook_event_name": "Stop", "account_id": "acc", "created_at": t0.Add(time.Minute)}))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": sid, "hook_event_name": "PreToolUse", "account_id": "acc", "created_at": t0}))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "other-session", "hook_event_name": "Other", "account_id": "acc", "created_at": t0}))

	doc := ok(s.FullSession(ctx, "acc", sid))
	eq(t, "session_id", doc["session_id"], sid)
	eq(t, "session cwd", doc["cwd"], "/tmp")
	if hasKey(doc, "_id") {
		t.Errorf("FullSession returned _id")
	}

	lines := docList(t, doc, "transcript_lines")
	eq(t, "transcript_lines sorted by seq", ints(lines, "seq"), []int{0, 1})
	for _, k := range []string{"_id", "session_id", "account_id", "host"} {
		if hasKey(lines[0], k) {
			t.Errorf("transcript line still has %s", k)
		}
	}
	eq(t, "transcript line keeps its line", lines[0].Line()["type"], "system")

	agents := docList(t, doc, "subagent_lines")
	eq(t, "subagent_lines sorted by subagent_id then seq", strs(agents, "subagent_id"), []string{"agent-x", "agent-x", "agent-y"})
	eq(t, "subagent seq order", ints(agents, "seq"), []int{0, 1, 0})
	for _, k := range []string{"_id", "session_id", "account_id", "host"} {
		if hasKey(agents[0], k) {
			t.Errorf("subagent line still has %s", k)
		}
	}

	blobs := docList(t, doc, "blobs")
	eq(t, "blobs sorted by blob_type then name", strs(blobs, "name"), []string{"h", "out.txt"})
	for _, k := range []string{"_id", "session_id", "account_id", "content"} {
		if hasKey(blobs[0], k) {
			t.Errorf("blob still has %s", k)
		}
	}
	eq(t, "blob keeps its type", blobs[1]["blob_type"], "tool-result")

	events := docList(t, doc, "hook_events")
	eq(t, "hook_events sorted by created_at", strs(events, "hook_event_name"), []string{"PreToolUse", "Stop"})
	for _, k := range []string{"_id", "session_id", "account_id"} {
		if hasKey(events[0], k) {
			t.Errorf("hook event still has %s", k)
		}
	}
}

// fullSessionPerAccount: what another account stored under the session's id
// is not joined to the account's session.
func fullSessionPerAccount(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	for i, account := range []string{"acc", "other"} {
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", i, "human", account)}))
		must(t, s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "a-" + account, Seq: 0, Line: map[string]any{}, AccountID: account}))
		must(t, s.UpsertBlob(ctx, blob("s1", "tool-result", "b-"+account, "x", account)))
		must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "hook_event_name": "E-" + account, "account_id": account, "created_at": t0}))
	}
	doc := ok(s.FullSession(ctx, "acc", "s1"))
	eq(t, "transcript lines", ints(docList(t, doc, "transcript_lines"), "seq"), []int{0})
	eq(t, "subagent lines", strs(docList(t, doc, "subagent_lines"), "subagent_id"), []string{"a-acc"})
	eq(t, "blobs", strs(docList(t, doc, "blobs"), "name"), []string{"b-acc"})
	eq(t, "hook events", strs(docList(t, doc, "hook_events"), "hook_event_name"), []string{"E-acc"})
}

func fullSessionEmpty(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	doc := ok(s.FullSession(ctx, "acc", "s1"))
	for _, k := range []string{"transcript_lines", "subagent_lines", "blobs", "hook_events"} {
		if got := docList(t, doc, k); len(got) != 0 {
			t.Errorf("%s = %#v, want empty", k, got)
		}
	}
}

func partsAreTheList(t *testing.T, s session.Store) {
	seed := func(account string, from, blobSize int) {
		must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1-" + account, AccountID: account, LastSeen: t0}))
		id := "s1-" + account
		var lines []session.TranscriptLine
		var subagent []session.SubagentLine
		for i := range session.MaxPartDocs + 3 {
			lines = append(lines, tl(id, from+i, "human", account))
			subagent = append(subagent, session.SubagentLine{SessionID: id, SubagentID: fmt.Sprint("a", i%2), Seq: i, Line: map[string]any{"n": float64(i)}, AccountID: account})
			must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": id, "hook_event_name": "Stop", "n": i, "account_id": account, "created_at": t0.Add(time.Duration(i) * time.Second)}))
		}
		must(t, s.UpsertTranscriptLines(ctx, lines))
		must(t, s.UpsertSubagentLines(ctx, subagent))
		for i := range 3 { // two of acc's are more than one part holds
			must(t, s.UpsertBlob(ctx, blob(id, "tool-result", fmt.Sprint("b", 3-i), strings.Repeat("x", blobSize), account)))
		}
	}
	seed("acc", 0, session.MaxPartBytes*2/3)
	seed("other", 7, 1)
	read := func(account, id, list string) []session.Doc {
		got := []session.Doc{}
		must(t, s.EachPart(ctx, account, id, list, func(at int, docs []session.Doc) error {
			if at != len(got) {
				t.Errorf("%s: a part at %d after %d documents", list, at, len(got))
			}
			got = append(got, docs...)
			return nil
		}))
		return got
	}
	full := ok(s.FullSession(ctx, "acc", "s1-acc"))
	for _, list := range session.FullLists {
		want := docList(t, full, list)
		if list == session.ListBlobs {
			want = ok(s.Blobs(ctx, "acc", "s1-acc"))
		}
		if len(want) < 3 {
			t.Fatalf("%s: %d documents are stored", list, len(want))
		}
		eq(t, list, read("acc", "s1-acc", list), want)
		eq(t, list+" of a session the account does not have", read("acc", "s1-other", list), []session.Doc{})
		stop := errors.New("stop")
		calls := 0
		if err := s.EachPart(ctx, "acc", "s1-acc", list, func(int, []session.Doc) error { calls++; return stop }); err != stop || calls != 1 {
			t.Errorf("%s: %d calls, err = %v, want the error of the first", list, calls, err)
		}
	}
	if err := s.EachPart(ctx, "acc", "s1-acc", "sessions", func(int, []session.Doc) error { return nil }); err == nil {
		t.Error("a list that no session has is read")
	}
}

func fullSessionLists(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "human", "acc")}))
	must(t, s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "a", Line: map[string]any{}, AccountID: "acc"}))
	must(t, s.UpsertBlob(ctx, blob("s1", "tool-result", "b", "x", "acc")))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "hook_event_name": "Stop", "account_id": "acc", "created_at": t0}))
	all := ok(s.FullSession(ctx, "acc", "s1"))
	for _, lists := range [][]string{{session.ListTranscript}, {session.ListSubagents}, {session.ListBlobs}, {session.ListHookEvents}, {session.ListBlobs, session.ListTranscript}} {
		want := session.Doc{}
		for k, v := range all {
			if !slices.Contains(session.FullLists, k) || slices.Contains(lists, k) {
				want[k] = v
			}
		}
		eq(t, fmt.Sprint("only ", lists), ok(s.FullSession(ctx, "acc", "s1", lists...)), want)
	}
	if _, err := s.FullSession(ctx, "acc", "missing", session.ListTranscript); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("missing session: err = %v, want ErrNotFound", err)
	}
}

// numberedEvent stores an event of s1 with the number n, created at at.
func numberedEvent(t *testing.T, s session.Store, n int, at any) {
	t.Helper()
	ev := session.Doc{"session_id": "s1", "account_id": "acc", "hook_event_name": "Stop", "n": n}
	if at != nil {
		ev["created_at"] = at
	}
	must(t, s.InsertHookEvent(ctx, ev))
}

func hookEventPages(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	numberedEvent(t, s, 100, nil) // two without a time
	numberedEvent(t, s, 101, nil)
	for i := range 20 { // five of the same time each
		numberedEvent(t, s, i, t0.Add(time.Duration(i/5)*time.Second))
	}
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "other", "hook_event_name": "Stop", "n": 200, "created_at": t0}))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s2", "account_id": "acc", "hook_event_name": "Stop", "n": 201, "created_at": t0}))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "hook_event_name": session.MemoryEventName,
		"n": 102, "memory": session.Doc{"id": "m1", "hash": "h1"}, "created_at": t0}))
	want := docList(t, ok(s.FullSession(ctx, "acc", "s1", session.ListHookEvents)), "hook_events")
	eq(t, "events", len(want), 23)
	for _, limit := range []int{1, 2, 3, 7, 23, 0} {
		var got []session.Doc
		q := session.HookEventQuery{AccountID: "acc", SessionID: "s1", Limit: limit}
		for {
			page := ok(s.HookEvents(ctx, q))
			got = append(got, page.Events...)
			if q.After = page.Next; page.Next == "" || len(got) > len(want) {
				break
			}
			if limit > 0 && len(page.Events) != limit {
				t.Fatalf("limit %d: a page of %d events with a next one", limit, len(page.Events))
			}
		}
		eq(t, fmt.Sprintf("the pages of %d", limit), got, want)
	}

	// Between the pages an event given is deleted, and others come in before
	// and at the time the pages have reached, and after it.
	seen := map[string]int{}
	q := session.HookEventQuery{AccountID: "acc", SessionID: "s1", Limit: 9}
	for i := range 10 {
		page := ok(s.HookEvents(ctx, q))
		for _, d := range page.Events {
			seen[fmt.Sprint(d["n"])]++
		}
		if q.After = page.Next; page.Next == "" {
			break
		}
		if i == 0 {
			ok(s.DeleteMemory(ctx, session.MemoryDelete{AccountID: "acc", IDs: []string{"m1"}}))
			numberedEvent(t, s, 300, t0.Add(-time.Hour))
			numberedEvent(t, s, 301, t0.Add(time.Second))
			numberedEvent(t, s, 302, t0.Add(time.Hour))
		}
	}
	for n := range 20 {
		eq(t, fmt.Sprintf("event %d is given", n), seen[fmt.Sprint(n)], 1)
	}
	eq(t, "a later event is given", seen["302"], 1)
	for n, times := range seen {
		eq(t, "event "+n+" is given once", times, 1)
	}

	eq(t, "a session of nobody", ok(s.HookEvents(ctx, session.HookEventQuery{AccountID: "acc", SessionID: "missing"})), session.HookEventPage{Events: []session.Doc{}})
	if _, err := s.HookEvents(ctx, session.HookEventQuery{AccountID: "acc", SessionID: "s1", After: "no page's"}); err == nil {
		t.Error("an After that no page gave is taken")
	}
}

func hookEventOffsets(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	numberedEvent(t, s, 100, nil)
	for i := range 12 {
		numberedEvent(t, s, i, t0.Add(time.Duration(i/4)*time.Second))
	}
	want := docList(t, ok(s.FullSession(ctx, "acc", "s1", session.ListHookEvents)), "hook_events")
	for offset := range 14 {
		got := []session.Doc{}
		q := session.HookEventQuery{AccountID: "acc", SessionID: "s1", Offset: offset, Limit: 2}
		for {
			page := ok(s.HookEvents(ctx, q))
			got = append(got, page.Events...)
			if page.Next == "" || len(got) > len(want) {
				break
			}
			q.After, q.Offset = page.Next, 0
		}
		eq(t, fmt.Sprintf("the pages from offset %d", offset), got, want[min(offset, len(want)):])
	}
	q := session.HookEventQuery{AccountID: "acc", SessionID: "s1", Limit: 2}
	q.Offset = -3
	eq(t, "a negative offset", ok(s.HookEvents(ctx, q)).Events, want[:2])
	q.Offset = 1
	next := ok(s.HookEvents(ctx, q)).Next
	q.After, q.Offset = next, -3
	eq(t, "a negative offset after a page", ok(s.HookEvents(ctx, q)).Events, want[3:5])
	for _, after := range []string{"", next} {
		q.After, q.Offset = after, math.MaxInt
		eq(t, fmt.Sprintf("the largest offset after %q", after), ok(s.HookEvents(ctx, q)), session.HookEventPage{Events: []session.Doc{}})
	}
}

func hookEventPageSize(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	for i, size := range []int{session.MaxHookEventBytes + 1, session.MaxHookEventBytes / 2, session.MaxHookEventBytes / 3, session.MaxHookEventBytes / 3} {
		must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "n": i, "text": strings.Repeat("x", size), "created_at": t0.Add(time.Duration(i) * time.Second)}))
	}
	var sizes []int
	q := session.HookEventQuery{AccountID: "acc", SessionID: "s1"}
	for {
		page := ok(s.HookEvents(ctx, q))
		sizes = append(sizes, len(page.Events))
		if q.After = page.Next; page.Next == "" || len(sizes) > 4 {
			break
		}
	}
	eq(t, "events of each page", sizes, []int{1, 2, 1})
}

func fullSessionNotFound(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	if _, err := s.FullSession(ctx, "other", "s1"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("foreign account: err = %v, want ErrNotFound", err)
	}
	if _, err := s.FullSession(ctx, "acc", "missing"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("missing session: err = %v, want ErrNotFound", err)
	}
}

func unenrichedSelection(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc"), tl("s1", 1, "b", "acc"), tl("s1", 2, "c", "acc")}))
	pending := ok(s.Unenriched(ctx, "transcript_lines", "hook-linker", 10))
	eq(t, "all pending", len(pending), 3)
	for _, d := range pending {
		if !hasKey(d, "_id") {
			t.Fatalf("Unenriched dropped _id: %#v", d)
		}
	}
	bySeq := map[int]any{}
	for _, d := range pending {
		bySeq[num(d["seq"])] = d["_id"]
	}

	must(t, s.SetEnrichment(ctx, "transcript_lines", bySeq[0], "hook-linker", session.Doc{"ok": true}))
	must(t, s.SetEnrichmentFailure(ctx, "transcript_lines", bySeq[1], "hook-linker", "boom", t0))
	must(t, s.SetEnrichmentSkipped(ctx, "transcript_lines", bySeq[2], "hook-linker"))

	eq(t, "enriched, failed and skipped documents leave the queue", len(ok(s.Unenriched(ctx, "transcript_lines", "hook-linker", 10))), 0)

	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 3, "d", "acc")}))
	left := ok(s.Unenriched(ctx, "transcript_lines", "hook-linker", 10))
	eq(t, "only the untouched document is pending", ints(left, "seq"), []int{3})
	eq(t, "a different enricher still sees all", len(ok(s.Unenriched(ctx, "transcript_lines", "other", 10))), 4)
	eq(t, "limit", len(ok(s.Unenriched(ctx, "transcript_lines", "other", 2))), 2)
	eq(t, "other collection is independent", len(ok(s.Unenriched(ctx, "hook_events", "hook-linker", 10))), 0)
}

// unenrichedSince: a since before the writes sees every pending document,
// and only pending ones; one after them sees none; a zero
// since is Unenriched. (Stores may round since down by up to a second, so
// the exact boundary is not tested.)
func unenrichedSince(t *testing.T, s session.Store) {
	before := time.Now().Add(-2 * time.Second)
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc"), tl("s1", 1, "b", "acc"), tl("s1", 2, "c", "acc")}))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "tool_name": "Bash"}))

	all := ok(s.UnenrichedSince(ctx, "transcript_lines", "e", before, 10))
	sort.Slice(all, func(i, j int) bool { return num(all[i]["seq"]) < num(all[j]["seq"]) })
	eq(t, "every document stored after since", ints(all, "seq"), []int{0, 1, 2})
	for _, d := range all {
		if !hasKey(d, "_id") {
			t.Fatalf("UnenrichedSince dropped _id: %#v", d)
		}
	}
	eq(t, "limit", len(ok(s.UnenrichedSince(ctx, "transcript_lines", "e", before, 2))), 2)
	eq(t, "zero since is the whole queue", len(ok(s.UnenrichedSince(ctx, "transcript_lines", "e", time.Time{}, 10))), 3)
	eq(t, "since after every write", len(ok(s.UnenrichedSince(ctx, "transcript_lines", "e", time.Now().Add(time.Hour), 10))), 0)
	eq(t, "other collection", len(ok(s.UnenrichedSince(ctx, "hook_events", "e", before, 10))), 1)

	must(t, s.SetEnrichment(ctx, "transcript_lines", all[0]["_id"], "e", session.Doc{"ok": true}))
	must(t, s.SetEnrichmentFailure(ctx, "transcript_lines", all[1]["_id"], "e", "boom", t0))
	eq(t, "enriched and failed documents leave the bounded queue", ints(ok(s.UnenrichedSince(ctx, "transcript_lines", "e", before, 10)), "seq"), []int{2})
	eq(t, "a different enricher still sees all", len(ok(s.UnenrichedSince(ctx, "transcript_lines", "other", before, 10))), 3)
}

// unenrichedAfter: pages from a nil after, each starting after the last
// _id of the one before, return every pending document exactly once, in
// the order the documents were stored; documents that leave the queue
// leave the pages, and one stored after the walk passed is on a later page.
func unenrichedAfter(t *testing.T, s session.Store) {
	var lines []session.TranscriptLine
	for i := range 5 {
		lines = append(lines, tl("s1", i, "x", "acc"))
	}
	must(t, s.UpsertTranscriptLines(ctx, lines))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "tool_name": "Bash"}))

	walk := func(enricher string, limit int) [][]int {
		t.Helper()
		var pages [][]int
		var after any
		for range 10 {
			docs := ok(s.UnenrichedAfter(ctx, "transcript_lines", enricher, after, time.Time{}, limit))
			if len(docs) == 0 {
				return pages
			}
			for _, d := range docs {
				if !hasKey(d, "_id") {
					t.Fatalf("UnenrichedAfter dropped _id: %#v", d)
				}
			}
			pages = append(pages, ints(docs, "seq"))
			after = docs[len(docs)-1]["_id"]
		}
		t.Fatalf("UnenrichedAfter never ran out of pages: %v", pages)
		return nil
	}
	eq(t, "pages of two in store order", walk("e", 2), [][]int{{0, 1}, {2, 3}, {4}})
	eq(t, "one page holds all", walk("e", 10), [][]int{{0, 1, 2, 3, 4}})
	eq(t, "other collection", len(ok(s.UnenrichedAfter(ctx, "hook_events", "e", nil, time.Time{}, 10))), 1)

	first := ok(s.UnenrichedAfter(ctx, "transcript_lines", "e", nil, time.Time{}, 2))
	must(t, s.SetEnrichment(ctx, "transcript_lines", first[0]["_id"], "e", session.Doc{"ok": true}))
	must(t, s.SetEnrichmentSkipped(ctx, "transcript_lines", first[1]["_id"], "e"))
	eq(t, "enriched and skipped documents leave the pages", walk("e", 2), [][]int{{2, 3}, {4}})
	eq(t, "a different enricher still sees all", walk("other", 10), [][]int{{0, 1, 2, 3, 4}})

	third := ok(s.UnenrichedAfter(ctx, "transcript_lines", "e", nil, time.Time{}, 1))
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 5, "y", "acc")}))
	eq(t, "a document stored after the walk passed is on a later page", ints(ok(s.UnenrichedAfter(ctx, "transcript_lines", "e", third[0]["_id"], time.Time{}, 10)), "seq"), []int{3, 4, 5})

	eq(t, "before ahead of every write bounds nothing", len(ok(s.UnenrichedAfter(ctx, "transcript_lines", "e", nil, time.Now().Add(time.Hour), 10))), 4)
	eq(t, "before ahead of every write, after the last _id", len(ok(s.UnenrichedAfter(ctx, "transcript_lines", "e", third[0]["_id"], time.Now().Add(time.Hour), 10))), 3)
	eq(t, "before every write sees none", len(ok(s.UnenrichedAfter(ctx, "transcript_lines", "e", nil, time.Now().Add(-time.Hour), 10))), 0)
}

func setEnrichment(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc"), tl("s1", 1, "b", "acc")}))
	pending := ok(s.Unenriched(ctx, "transcript_lines", "e", 10))
	id0, seq0 := pending[0]["_id"], num(pending[0]["seq"])

	result := session.Doc{"tool_use_ids": []string{"t1"}}
	must(t, s.SetEnrichment(ctx, "transcript_lines", id0, "e", result))
	result["tool_use_ids"] = "mutated"
	must(t, s.SetEnrichment(ctx, "transcript_lines", "no-such-id", "e", session.Doc{}))

	lines := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))
	for _, l := range lines {
		if num(l["seq"]) == seq0 {
			eq(t, "enrichments.e.tool_use_ids", strList(l.Map("enrichments").Map("e")["tool_use_ids"]), []string{"t1"})
		} else if hasKey(l, "enrichments") {
			t.Errorf("enrichment leaked to another document: %#v", l)
		}
	}
}

func setEnrichmentFailure(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc")}))
	id := ok(s.Unenriched(ctx, "transcript_lines", "e", 10))[0]["_id"]
	must(t, s.SetEnrichmentFailure(ctx, "transcript_lines", id, "e", "boom", t0))

	l := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))[0]
	failed := l.Map("enrichments").Map("e_failed")
	eq(t, "message", failed["message"], "boom")
	if !timeOf(t, failed, "at").Equal(t0) {
		t.Errorf("at = %v, want %v", failed["at"], t0)
	}
	if hasKey(l.Map("enrichments"), "e") {
		t.Errorf("failure also wrote the result key")
	}
}

func setEnrichmentSkipped(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc"), tl("s1", 1, "b", "acc")}))
	pending := ok(s.Unenriched(ctx, "transcript_lines", "e", 10))
	var skippedID any
	for _, d := range pending {
		if num(d["seq"]) == 0 {
			skippedID = d["_id"]
		}
	}
	must(t, s.SetEnrichmentSkipped(ctx, "transcript_lines", skippedID, "e"))

	eq(t, "skipped document leaves the queue", ints(ok(s.Unenriched(ctx, "transcript_lines", "e", 10)), "seq"), []int{1})
	eq(t, "a different enricher still sees both", len(ok(s.Unenriched(ctx, "transcript_lines", "other", 10))), 2)
	for _, l := range ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"})) {
		if num(l["seq"]) != 0 {
			continue
		}
		eq(t, "enrichments.e_skipped", l.Map("enrichments")["e_skipped"], true)
		if hasKey(l.Map("enrichments"), "e") {
			t.Errorf("skip also wrote the result key")
		}
	}
	must(t, s.SetEnrichmentSkipped(ctx, "transcript_lines", "no-such-id", "e"))
}

func requeueSkipped(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc"), tl("s1", 1, "b", "acc"), tl("s2", 0, "c", "other")}))
	for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "e", 10)) {
		must(t, s.SetEnrichmentSkipped(ctx, "transcript_lines", d["_id"], "e"))
		must(t, s.SetEnrichmentSkipped(ctx, "transcript_lines", d["_id"], "f"))
	}
	eq(t, "all skipped", len(ok(s.Unenriched(ctx, "transcript_lines", "e", 10))), 0)

	eq(t, "requeued", ok(s.RequeueSkipped(ctx, "transcript_lines", "acc", "e")), int64(2))
	back := ok(s.Unenriched(ctx, "transcript_lines", "e", 10))
	eq(t, "the account's lines are queued again", len(back), 2)
	for _, d := range back {
		eq(t, "account", d["account_id"], "acc")
	}
	eq(t, "another enricher's marks stay", len(ok(s.Unenriched(ctx, "transcript_lines", "f", 10))), 0)
	eq(t, "nothing left to requeue", ok(s.RequeueSkipped(ctx, "transcript_lines", "acc", "e")), int64(0))
	if _, err := s.RequeueSkipped(ctx, "transcript_lines", "", "e"); !errors.Is(err, session.ErrNoAccount) {
		t.Errorf("empty account: err = %v, want ErrNoAccount", err)
	}
}

func hookEventIDsByToolUse(t *testing.T, s session.Store) {
	for _, ev := range []session.Doc{
		callEvent("s1", "claude-code", "tu1"),
		callEvent("s1", "claude-code", "tu2"),
		callEvent("s1", "claude-code", "tu3"),
		callEvent("s1", "codex", "call-7"),
		callEvent("s2", "claude-code", "tu1"),
		// The raw tool_use_id is not what the lookup reads, and an event without a call id never matches.
		{"session_id": "s1", "account_id": "acc", "tool_use_id": "tu9"},
		{"session_id": "s1", "account_id": "acc"},
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	want := storedEventIDs(t, s, func(d session.Doc) bool {
		id := callID(d)
		return d["session_id"] == "s1" && (id == "tu1" || id == "tu2" || id == "call-7")
	})
	eq(t, "three of them", len(want), 3)
	eq(t, "ids of the session's matching events, a Codex one by its call id",
		sorted(ok(s.HookEventIDsByToolUse(ctx, "acc", "s1", []string{"tu1", "tu2", "call-7", "tu9", "absent"}))), want)
	eq(t, "empty list", len(ok(s.HookEventIDsByToolUse(ctx, "acc", "s1", nil))), 0)
}

// hookEventIDsPerAccount: an account gets no id of another account's event,
// even for the same session and call ids, and an event stored without an
// account, or with an empty one, is found only by the empty account.
func hookEventIDsPerAccount(t *testing.T, s session.Store) {
	without := callEvent("s1", "claude-code", "tu1")
	delete(without, "account_id")
	for _, ev := range []session.Doc{
		callEvent("s1", "claude-code", "tu1"),
		callEventOf("other", "s1", "claude-code", "tu1"),
		callEventOf("other", "s1", "codex", "call-7"),
		callEventOf("other", "s2", "claude-code", "tu2"),
		without,
		callEventOf("", "s1", "claude-code", "tu1"),
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	all := []string{"tu1", "tu2", "call-7"}
	of := func(account, sid string) []string {
		return storedEventIDs(t, s, func(d session.Doc) bool {
			return strOr(d["account_id"]) == account && (sid == "" || d["session_id"] == sid)
		})
	}
	for _, c := range []struct {
		name, account, sid string
		count              int
	}{
		{"the account's own event in the session", "acc", "s1", 1},
		{"the account's own event in every session", "acc", "", 1},
		{"no event in a session only the other account has", "acc", "s2", 0},
		{"the other account's events in the session", "other", "s1", 2},
		{"the other account's events in every session", "other", "", 3},
		{"nothing for an account without events", "third", "", 0},
		{"the empty account finds only the events without an account or with an empty one", "", "s1", 2},
		{"the empty account finds only the events without an account or with an empty one, in every session", "", "", 2},
	} {
		want := of(c.account, c.sid)
		eq(t, c.name+": count", len(want), c.count)
		eq(t, c.name, sorted(ok(s.HookEventIDsByToolUse(ctx, c.account, c.sid, all))), want)
	}
}

// storedEventIDs are the sorted ids of the stored hook events match selects.
func storedEventIDs(t *testing.T, s session.Store, match func(session.Doc) bool) []string {
	t.Helper()
	ids := []string{}
	for _, d := range ok(s.Unenriched(ctx, "hook_events", "probe", 100)) {
		if match(d) {
			ids = append(ids, idString(d["_id"]))
		}
	}
	return sorted(ids)
}

// callEvent is a tool.pre hook event of the agent with the given call id,
// of the account "acc".
func callEvent(sid, agent, id string) session.Doc { return callEventOf("acc", sid, agent, id) }

func callEventOf(account, sid, agent, id string) session.Doc {
	return session.Doc{"session_id": sid, "account_id": account, "agent_event": agentEvent(agent, "tool.pre", "t", "other", id, nil)}
}

func callID(d session.Doc) string { return strOr(d.Map("agent_event").Map("tool")["call_id"]) }

func strOr(v any) string { s, _ := v.(string); return s }

func hookEventIDsAcrossSessions(t *testing.T, s session.Store) {
	for _, ev := range []session.Doc{
		callEvent("s1", "claude-code", "tu1"),
		callEvent("s2", "codex", "tu1"),
		callEvent("s2", "claude-code", "tu9"),
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	want := storedEventIDs(t, s, func(d session.Doc) bool { return callID(d) == "tu1" })
	eq(t, "count", len(want), 2)
	eq(t, "ids of matching events in every session", sorted(ok(s.HookEventIDsByToolUse(ctx, "acc", "", []string{"tu1"}))), want)
}

func returnedDocsAreCopies(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", Cwd: "/a", LastSeen: t0}))
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc")}))
	must(t, s.UpsertSubagentLine(ctx, sub("s1", "ag", 0, "acc")))
	must(t, s.UpsertBlob(ctx, blob("s1", "tool-result", "n", "c", "acc")))
	must(t, s.InsertHookEvent(ctx, bash("s1", "acc", "git x", t0)))

	got := ok(s.GetSession(ctx, "acc", "s1"))
	got["cwd"] = "mutated"
	eq(t, "session unchanged", ok(s.GetSession(ctx, "acc", "s1"))["cwd"], "/a")

	lines := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))
	lines[0].Line()["type"] = "mutated"
	again := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))
	eq(t, "nested line unchanged", again[0].Line()["type"], "a")

	full := ok(s.FullSession(ctx, "acc", "s1"))
	docList(t, full, "transcript_lines")[0].Line()["type"] = "mutated"
	docList(t, full, "subagent_lines")[0].Line()["type"] = "mutated"
	docList(t, full, "blobs")[0]["name"] = "mutated"
	docList(t, full, "hook_events")[0].ToolInput()["command"] = "mutated"
	full["cwd"] = "mutated"
	again2 := ok(s.FullSession(ctx, "acc", "s1"))
	eq(t, "full session cwd", again2["cwd"], "/a")
	eq(t, "full session transcript line", docList(t, again2, "transcript_lines")[0].Line()["type"], "a")
	eq(t, "full session subagent line", docList(t, again2, "subagent_lines")[0].Line()["type"], "user")
	eq(t, "full session blob name", docList(t, again2, "blobs")[0]["name"], "n")
	eq(t, "full session hook event", docList(t, again2, "hook_events")[0].ToolInput()["command"], "git x")

	ok(s.SubagentLines(ctx, "acc", "s1", "ag"))[0].Line()["type"] = "mutated"
	eq(t, "subagent lines are copies", ok(s.SubagentLines(ctx, "acc", "s1", "ag"))[0].Line()["type"], "user")
	ok(s.Blobs(ctx, "acc", "s1"))[0]["content"] = "mutated"
	eq(t, "blobs are copies", ok(s.Blobs(ctx, "acc", "s1"))[0]["content"], "c")
	ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 5}))[0]["cwd"] = "mutated"
	eq(t, "found sessions are copies", ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 5}))[0]["cwd"], "/a")
	ok(s.Unenriched(ctx, "hook_events", "e", 5))[0].ToolInput()["command"] = "mutated"
	eq(t, "unenriched documents are copies", ok(s.Unenriched(ctx, "hook_events", "e", 5))[0].ToolInput()["command"], "git x")
}

func findSessionsLimitCap(t *testing.T, s session.Store) {
	for i := 0; i < 501; i++ {
		must(t, s.UpsertSession(ctx, session.Session{SessionID: fmt.Sprint("s", i), AccountID: "acc", LastSeen: t0.Add(time.Duration(i) * time.Second)}))
	}
	for _, limit := range []int{0, -1, 600} {
		got := ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: limit}))
		eq(t, fmt.Sprint("count with limit ", limit), len(got), 500)
		eq(t, fmt.Sprint("newest first with limit ", limit), got[0]["session_id"], "s500")
	}
	eq(t, "limit below the cap", len(ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc", Limit: 3}))), 3)
}

func nonPositiveLimitIsUnlimited(t *testing.T, s session.Store) {
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 0, "a", "acc"), tl("s1", 1, "b", "acc"), tl("s1", 2, "c", "acc")}))
	for i := 0; i < 3; i++ {
		must(t, s.InsertHookEvent(ctx, bash("s1", "acc", "git x", t0.Add(time.Duration(i)*time.Minute))))
	}
	for _, limit := range []int{0, -1} {
		name := fmt.Sprint(" with limit ", limit)
		eq(t, "transcript lines"+name, len(ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1", Limit: limit}))), 3)
		eq(t, "transcript lines after offset"+name, len(ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1", Offset: 1, Limit: limit}))), 2)
		eq(t, "bash events"+name, len(ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "acc", PatternRe: "git", Limit: limit}))), 3)
		eq(t, "unenriched lines"+name, len(ok(s.Unenriched(ctx, "transcript_lines", "e", limit))), 3)
		eq(t, "unenriched hook events"+name, len(ok(s.Unenriched(ctx, "hook_events", "e", limit))), 3)
	}
}

// storedInputsAreCopies checks that mutating a value after handing it to the
// store does not change what the store holds.
func storedInputsAreCopies(t *testing.T, s session.Store) {
	ip := "10.0.0.1"
	host := &session.HostInfo{Hostname: "h", IP: &ip}
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0, Host: host}))

	line := map[string]any{"type": "a", "nested": map[string]any{"k": "v"}}
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Seq: 0, Line: line, AccountID: "acc", Host: host}}))
	subLine := map[string]any{"type": "a"}
	must(t, s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "ag", Seq: 0, Line: subLine, AccountID: "acc"}))
	host.Hostname = "mutated"
	ip = "mutated"
	line["type"] = "mutated"
	line["nested"].(map[string]any)["k"] = "mutated"
	subLine["type"] = "mutated"

	got := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "session host.hostname", got.Map("host")["hostname"], "h")
	eq(t, "session host.ip", got.Map("host")["ip"], "10.0.0.1")
	stored := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "s1"}))[0]
	eq(t, "transcript line type", stored.Line()["type"], "a")
	eq(t, "transcript line nested", stored.Line().Map("nested")["k"], "v")
	eq(t, "transcript host.hostname", stored.Map("host")["hostname"], "h")
	eq(t, "subagent line type", ok(s.SubagentLines(ctx, "acc", "s1", "ag"))[0].Line()["type"], "a")
}

// memoryEvent is a MemorySaved event as the memory ingest posts it, once the
// daemon has stamped account_id and created_at.
func memoryEvent(sid, acc, kind, text string, at time.Time) session.Doc {
	return session.Doc{
		"session_id": sid, "account_id": acc, "hook_event_name": session.MemoryEventName, "cwd": "/p/" + sid, "created_at": at,
		"memory": session.Doc{"kind": kind, "file": "now.md", "text": text, "hash": "h-" + acc + "-" + text},
	}
}

func memoryEvents(t *testing.T, s session.Store) {
	for _, ev := range []session.Doc{
		memoryEvent("s1", "acc", "entry", "## 09:15 | main\nFixed the Daemon restart", t0),
		memoryEvent("s1", "acc", "handoff", "Next: wire the daemon listener", t0.Add(time.Minute)),
		memoryEvent("s2", "acc", "recent", "week of DAEMON work", t0.Add(2*time.Minute)),
		memoryEvent("s3", "other", "entry", "daemon elsewhere", t0.Add(3*time.Minute)),
		{"session_id": "s1", "account_id": "acc", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": session.Doc{"command": "daemon"}, "created_at": t0},
		{"session_id": "s1", "account_id": "acc", "hook_event_name": session.MemoryEventName, "memory": session.Doc{"kind": "entry", "text": 7, "hash": "h-odd"}, "created_at": t0},
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	texts := func(q session.MemoryQuery) []string {
		var out []string
		for _, d := range ok(s.MemoryEvents(ctx, q)) {
			out = append(out, d.Map("memory")["text"].(string))
		}
		return out
	}
	eq(t, "regex is case-insensitive, newest first, own account and memory events only",
		texts(session.MemoryQuery{AccountID: "acc", PatternRe: "daemon", Limit: 10}),
		[]string{"week of DAEMON work", "Next: wire the daemon listener", "## 09:15 | main\nFixed the Daemon restart"})
	eq(t, "kind filter", texts(session.MemoryQuery{AccountID: "acc", PatternRe: "daemon", Kinds: []string{"handoff", "recent"}, Limit: 10}),
		[]string{"week of DAEMON work", "Next: wire the daemon listener"})
	eq(t, "session scoping", texts(session.MemoryQuery{AccountID: "acc", PatternRe: "daemon", SessionIDs: []string{"s1"}, Limit: 10}),
		[]string{"Next: wire the daemon listener", "## 09:15 | main\nFixed the Daemon restart"})
	eq(t, "empty pattern matches every text", len(texts(session.MemoryQuery{AccountID: "acc", Limit: 10})), 3)
	eq(t, "limit", texts(session.MemoryQuery{AccountID: "acc", Limit: 1}), []string{"week of DAEMON work"})
	eq(t, "no match", texts(session.MemoryQuery{AccountID: "acc", PatternRe: "zzz", Limit: 10}), []string(nil))

	got := ok(s.MemoryEvents(ctx, session.MemoryQuery{AccountID: "acc", PatternRe: "wire", Limit: 10}))
	if len(got) != 1 {
		t.Fatalf("got %d events, want 1", len(got))
	}
	eq(t, "projection fields", sortedKeys(got[0]), []string{"created_at", "cwd", "memory", "session_id"})
	eq(t, "cwd", got[0]["cwd"], "/p/s1")
	eq(t, "memory.kind", got[0].Map("memory")["kind"], "handoff")
	if !timeOf(t, got[0], "created_at").Equal(t0.Add(time.Minute)) {
		t.Errorf("created_at = %v", got[0]["created_at"])
	}
}

// limitSample is a LimitsSampled event as `hook status` posts it, once the
// daemon has stamped account_id and created_at.
func limitSample(sid, acc string, used float64, at time.Time) session.Doc {
	return session.Doc{
		"session_id": sid, "account_id": acc, "hook_event_name": session.LimitsEventName, "cwd": "/p/" + sid,
		"created_at": at, "sampled_at": at.UTC().Format(time.RFC3339Nano),
		"model":          session.Doc{"id": "claude-fable-5-1", "display_name": "Fable 5.1"},
		"version":        "2.1.0",
		"context_window": session.Doc{"used_percentage": used, "context_window_size": 1000000},
		"rate_limits":    session.Doc{"five_hour": session.Doc{"used_percentage": 12.0, "resets_at": 1760400000}},
		"cost":           session.Doc{"total_cost_usd": 0.5},
	}
}

func limitSamples(t *testing.T, s session.Store) {
	for _, ev := range []session.Doc{
		limitSample("s1", "acc", 10, t0),
		limitSample("s1", "acc", 20, t0.Add(time.Minute)),
		limitSample("s2", "acc", 30, t0.Add(2*time.Minute)),
		limitSample("s3", "other", 40, t0.Add(3*time.Minute)),
		{"session_id": "s1", "account_id": "acc", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": session.Doc{"command": "x"}, "created_at": t0},
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	used := func(q session.LimitQuery) []float64 {
		var out []float64
		for _, d := range ok(s.LimitSamples(ctx, q)) {
			switch v := d.Map("context_window")["used_percentage"].(type) {
			case float64:
				out = append(out, v)
			case int:
				out = append(out, float64(v))
			case int32:
				out = append(out, float64(v))
			case int64:
				out = append(out, float64(v))
			default:
				t.Fatalf("used_percentage is %T", v)
			}
		}
		return out
	}
	eq(t, "own account and usage events only, newest first", used(session.LimitQuery{AccountID: "acc", Limit: 10}), []float64{30, 20, 10})
	eq(t, "session scoping", used(session.LimitQuery{AccountID: "acc", SessionIDs: []string{"s1"}, Limit: 10}), []float64{20, 10})
	eq(t, "since", used(session.LimitQuery{AccountID: "acc", Since: t0.Add(time.Minute), Limit: 10}), []float64{30, 20})
	eq(t, "limit", used(session.LimitQuery{AccountID: "acc", Limit: 1}), []float64{30})
	eq(t, "unknown session", len(used(session.LimitQuery{AccountID: "acc", SessionIDs: []string{"zzz"}, Limit: 10})), 0)

	got := ok(s.LimitSamples(ctx, session.LimitQuery{AccountID: "acc", SessionIDs: []string{"s2"}, Limit: 10}))
	if len(got) != 1 {
		t.Fatalf("got %d events, want 1", len(got))
	}
	eq(t, "projection fields", sortedKeys(got[0]), []string{"context_window", "cost", "created_at", "cwd", "model", "rate_limits", "sampled_at", "session_id", "version"})
	eq(t, "cwd", got[0]["cwd"], "/p/s2")
	eq(t, "model id", got[0].Map("model")["id"], "claude-fable-5-1")
	if !timeOf(t, got[0], "created_at").Equal(t0.Add(2 * time.Minute)) {
		t.Errorf("created_at = %v", got[0]["created_at"])
	}
}

func otelEvent(sid, account, prompt, name string, seq int64, at time.Time) session.OtelEvent {
	return session.OtelEvent{AccountID: account, SessionID: sid, PromptID: prompt, Name: name, Sequence: seq, Timestamp: at,
		Attributes: session.Doc{"model": "claude-fable-5-1", "input_tokens": int64(seq * 10)}}
}

func otelEvents(t *testing.T, s session.Store) {
	batch := []session.OtelEvent{
		otelEvent("s1", "acc", "p1", "api_request", 1, t0),
		otelEvent("s1", "acc", "p1", "tool_result", 2, t0.Add(time.Second)),
		otelEvent("s1", "acc", "p2", "api_request", 3, t0.Add(2*time.Second)),
		otelEvent("s2", "acc", "p3", "api_error", 1, t0.Add(3*time.Second)),
		otelEvent("s1", "other", "p1", "api_request", 1, t0),
	}
	batch[2].Redacted = []string{"api-key"}
	eq(t, "all new", ok(s.InsertOtelEvents(ctx, batch)), len(batch))
	// An exporter's retry: the same events again, one of them new.
	again := append([]session.OtelEvent{}, batch[:2]...)
	again = append(again, otelEvent("s1", "acc", "p2", "api_request", 4, t0.Add(4*time.Second)))
	eq(t, "only the new one", ok(s.InsertOtelEvents(ctx, again)), 1)
	eq(t, "an empty batch", ok(s.InsertOtelEvents(ctx, nil)), 0)

	seqs := func(q session.OtelQuery) []int64 {
		var out []int64
		for _, d := range ok(s.OtelEvents(ctx, q)) {
			out = append(out, int64(num(d["sequence"])))
		}
		return out
	}
	eq(t, "own account, newest first", seqs(session.OtelQuery{AccountID: "acc"}), []int64{4, 1, 3, 2, 1})
	eq(t, "session", seqs(session.OtelQuery{AccountID: "acc", SessionIDs: []string{"s1"}}), []int64{4, 3, 2, 1})
	eq(t, "names", seqs(session.OtelQuery{AccountID: "acc", Names: []string{"api_request"}}), []int64{4, 3, 1})
	eq(t, "prompt", seqs(session.OtelQuery{AccountID: "acc", PromptID: "p1"}), []int64{2, 1})
	eq(t, "since", seqs(session.OtelQuery{AccountID: "acc", Since: t0.Add(2 * time.Second)}), []int64{4, 1, 3})
	eq(t, "limit", seqs(session.OtelQuery{AccountID: "acc", Limit: 2}), []int64{4, 1})
	eq(t, "the other account", seqs(session.OtelQuery{AccountID: "other"}), []int64{1})
	eq(t, "unknown session", len(seqs(session.OtelQuery{AccountID: "acc", SessionIDs: []string{"zzz"}})), 0)

	got := ok(s.OtelEvents(ctx, session.OtelQuery{AccountID: "acc", PromptID: "p2", Limit: 1, Since: t0.Add(2 * time.Second), Names: []string{"api_request"}, SessionIDs: []string{"s1"}}))
	if len(got) != 1 {
		t.Fatalf("got %d events, want 1", len(got))
	}
	eq(t, "projection fields", sortedKeys(got[0]), []string{"attributes", "created_at", "name", "prompt_id", "sequence", "session_id", "timestamp"})
	eq(t, "name", got[0]["name"], "api_request")
	eq(t, "model attribute", got[0].Map("attributes")["model"], "claude-fable-5-1")
	eq(t, "tokens attribute", num(got[0].Map("attributes")["input_tokens"]), 40)
	if !timeOf(t, got[0], "timestamp").Equal(t0.Add(4 * time.Second)) {
		t.Errorf("timestamp = %v", got[0]["timestamp"])
	}
	redacted := ok(s.OtelEvents(ctx, session.OtelQuery{AccountID: "acc", PromptID: "p2", Names: []string{"api_request"}}))
	eq(t, "redacted rules kept", len(redacted), 2)
	if r := redacted[1]["redacted"]; r == nil {
		t.Errorf("redacted = %v, want the rule names", redacted[1])
	}
}

func otelEventsDeleted(t *testing.T, s session.Store) {
	for _, sid := range []string{"s1", "s2"} {
		must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: "acc", ProjectPath: "/p/" + sid}))
	}
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s3", AccountID: "other", ProjectPath: "/p/s3"}))
	ok(s.InsertOtelEvents(ctx, []session.OtelEvent{
		otelEvent("s1", "acc", "p1", "api_request", 1, t0),
		otelEvent("s2", "acc", "p2", "api_request", 1, t0),
		otelEvent("s3", "other", "p3", "api_request", 1, t0),
	}))
	ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", SessionIDs: []string{"s1"}}))
	eq(t, "s1's events go with it", len(ok(s.OtelEvents(ctx, session.OtelQuery{AccountID: "acc", SessionIDs: []string{"s1"}}))), 0)
	eq(t, "s2's stay", len(ok(s.OtelEvents(ctx, session.OtelQuery{AccountID: "acc", SessionIDs: []string{"s2"}}))), 1)
	if _, err := s.DeleteAccount(ctx, "acc"); errors.Is(err, session.ErrUnsupported) {
		return // a client adapter: the operator deletes accounts
	} else {
		must(t, err)
	}
	eq(t, "the account's events go with it", len(ok(s.OtelEvents(ctx, session.OtelQuery{AccountID: "acc"}))), 0)
	eq(t, "the other account's stay", len(ok(s.OtelEvents(ctx, session.OtelQuery{AccountID: "other"}))), 1)
}

func memoryEventsInvalidRegex(t *testing.T, s session.Store) {
	if _, err := s.MemoryEvents(ctx, session.MemoryQuery{AccountID: "acc", PatternRe: "(", Limit: 10}); err == nil {
		t.Error("invalid regex accepted")
	}
}

func memoryEventDedup(t *testing.T, s session.Store) {
	first := memoryEvent("s1", "acc", "entry", "same text", t0)
	must(t, s.InsertHookEvent(ctx, first))
	again := memoryEvent("s2", "acc", "day", "same text", t0.Add(time.Minute)) // same hash: moved into a today file
	must(t, s.InsertHookEvent(ctx, again))
	must(t, s.InsertHookEvent(ctx, memoryEvent("s1", "other", "entry", "same text", t0)))
	plain := session.Doc{"session_id": "s1", "account_id": "acc", "hook_event_name": "Stop"}
	must(t, s.InsertHookEvent(ctx, plain))
	must(t, s.InsertHookEvent(ctx, plain))

	mine := ok(s.MemoryEvents(ctx, session.MemoryQuery{AccountID: "acc", Limit: 10}))
	eq(t, "one record per account and hash", len(mine), 1)
	eq(t, "the first copy is kept", mine[0]["session_id"], "s1")
	eq(t, "another account keeps its own copy", len(ok(s.MemoryEvents(ctx, session.MemoryQuery{AccountID: "other", Limit: 10}))), 1)
	all := ok(s.Unenriched(ctx, "hook_events", "probe", 10))
	eq(t, "events without a hash are never deduplicated", len(all), 4)
}

func deleteAccount(t *testing.T, s session.Store) {
	for _, acc := range []string{"a", "b"} {
		must(t, s.UpsertSession(ctx, session.Session{SessionID: "s-" + acc, AccountID: acc, ProjectPath: "/p", LastSeen: t0}))
		must(t, s.InsertHookEvent(ctx, bash("s-"+acc, acc, "make "+acc, t0)))
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s-"+acc, 1, "user", acc), tl("s-"+acc, 2, "assistant", acc)}))
		must(t, s.UpsertSubagentLine(ctx, sub("s-"+acc, "agent", 1, acc)))
		must(t, s.UpsertBlob(ctx, blob("s-"+acc, "tool-result", "r", "x", acc)))
	}
	if _, err := s.DeleteAccount(ctx, ""); !errors.Is(err, session.ErrNoAccount) {
		t.Fatalf("DeleteAccount(\"\") = %v, want ErrNoAccount", err)
	}
	n := ok(s.DeleteAccount(ctx, "a"))
	if n < 6 {
		t.Errorf("deleted %d documents, want at least the 6 of account a", n)
	}
	if _, err := s.GetSession(ctx, "a", "s-a"); !errors.Is(err, session.ErrNotFound) {
		t.Errorf("a's session after delete: %v", err)
	}
	eq(t, "a's transcript lines", ok(s.CountTranscriptLines(ctx, "a", "s-a")), 0)
	eq(t, "a's blobs", len(ok(s.Blobs(ctx, "a", "s-a"))), 0)
	eq(t, "a's subagents", len(ok(s.SubagentIDs(ctx, "a", "s-a"))), 0)
	eq(t, "a's bash events", len(ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "a", PatternRe: "."}))), 0)
	// Account b is untouched.
	if _, err := s.GetSession(ctx, "b", "s-b"); err != nil {
		t.Errorf("b's session after a's delete: %v", err)
	}
	eq(t, "b's transcript lines", ok(s.CountTranscriptLines(ctx, "b", "s-b")), 2)
	eq(t, "b's blobs", len(ok(s.Blobs(ctx, "b", "s-b"))), 1)
	eq(t, "b's subagents", len(ok(s.SubagentIDs(ctx, "b", "s-b"))), 1)
	eq(t, "b's bash events", len(ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "b", PatternRe: "."}))), 1)
	eq(t, "a second delete", ok(s.DeleteAccount(ctx, "a")), int64(0))
}

func fileEvents(t *testing.T, s session.Store) {
	// v2 enrichments as the enrichers store them; the entries are matched to a row by file_path.
	stats := func(entries ...map[string]any) session.Doc {
		files := []any{}
		for _, e := range entries {
			files = append(files, e)
		}
		return session.Doc{"files": files}
	}
	stat := func(path, op string, added, removed int, span string) map[string]any {
		return map[string]any{"file_path": path, "op": op, "lines_added": added, "lines_removed": removed, "net_change": added - removed, "span": span}
	}
	tracked := func(entries ...map[string]any) session.Doc { return stats(entries...) }
	track := func(path, op, lang, art string) map[string]any {
		return map[string]any{"file_path": path, "op": op, "language": lang, "artifact_type": art}
	}
	event := func(sid, acc string, at time.Time, ae map[string]any, enrichments session.Doc) session.Doc {
		d := session.Doc{"session_id": sid, "account_id": acc, "created_at": at, "agent_event": ae}
		if enrichments != nil {
			d["enrichments"] = enrichments
		}
		return d
	}
	files := func(ae map[string]any, fs ...any) map[string]any {
		ae["tool"].(map[string]any)["files"] = fs
		return ae
	}
	withAgent := func(ae map[string]any, id, typ string) map[string]any {
		ae["subagent"] = map[string]any{"id": id, "type": typ}
		return ae
	}
	for _, ev := range []session.Doc{
		// Claude Code: a Read (pre), then an Edit (post, measured), the post tracked as Go.
		event("s1", "acc", t0, files(agentEvent("claude-code", "tool.pre", "Read", "file", "tu-read", nil), fileOp("/repo/main.go", "read")),
			session.Doc{"file-tracker-v2": tracked(track("/repo/main.go", "read", "go", "source"))}),
		event("s1", "acc", t0.Add(2*time.Minute), files(agentEvent("claude-code", "tool.post", "Edit", "file", "tu-edit", nil), fileOp("/repo/main.go", "edit")),
			session.Doc{"edit-diff-stats-v2": stats(stat("/repo/main.go", "edit", 2, 1, "L10-L12")), "file-tracker-v2": tracked(track("/repo/main.go", "edit", "go", "source"))}),
		// Codex: one apply_patch over three files, each measured on its own.
		event("s3", "acc", t0.Add(3*time.Minute), files(agentEvent("codex", "tool.post", "apply_patch", "file", "call-patch", nil),
			fileOp("a.go", "edit"), fileOp("b.go", "write"), fileOp("c.go", "delete")),
			session.Doc{"edit-diff-stats-v2": stats(stat("a.go", "edit", 2, 1, "L1-L3"), stat("b.go", "write", 5, 0, "L1-L5"), stat("c.go", "delete", 0, 4, "")),
				"file-tracker-v2": tracked(track("a.go", "edit", "go", "source"), track("b.go", "write", "go", "source"))}),
		// A subagent's read, under the parent's session id.
		event("s2", "acc", t0.Add(4*time.Minute), withAgent(files(agentEvent("claude-code", "tool.pre", "Read", "file", "tu-sub", nil), fileOp("/repo/README.md", "list")), "ag-1", "general-purpose"), nil),
		// A move keeps its source.
		event("s2", "acc", t0.Add(5*time.Minute), files(agentEvent("codex", "tool.post", "apply_patch", "file", "call-mv", nil), map[string]any{"path": "new.go", "op": "move", "from": "old.go"}),
			session.Doc{"edit-diff-stats-v2": stats(stat("new.go", "move", 0, 0, ""))}),
		// An unmeasured post Write is a row with zero lines and no span, as is an edit measured for another path only.
		event("s1", "acc", t0.Add(6*time.Minute), files(agentEvent("claude-code", "tool.post", "Write", "file", "tu-w", nil), fileOp("/repo/unmeasured.go", "write")), nil),
		// Not file rows: a pre Write, a post Read, a post with an empty files list, a post without any files, another account's read.
		event("s1", "acc", t0.Add(7*time.Minute), files(agentEvent("claude-code", "tool.pre", "Write", "file", "tu-w2", nil), fileOp("/repo/prewrite.go", "write")),
			session.Doc{"edit-diff-stats-v2": stats(stat("/repo/prewrite.go", "write", 1, 0, "L1"))}),
		event("s1", "acc", t0.Add(8*time.Minute), files(agentEvent("claude-code", "tool.post", "Read", "file", "tu-pr", nil), fileOp("/repo/postread.go", "read")), nil),
		event("s1", "acc", t0.Add(9*time.Minute), files(agentEvent("claude-code", "tool.post", "Edit", "file", "tu-o", nil), fileOp("/repo/other.go", "edit")),
			session.Doc{"edit-diff-stats-v2": stats(stat("/repo/elsewhere.go", "edit", 1, 1, "L1"))}),
		event("s1", "acc", t0.Add(10*time.Minute), files(agentEvent("codex", "tool.post", "apply_patch", "file", "call-empty", nil)), session.Doc{"edit-diff-stats-v2": stats()}),
		event("s1", "acc", t0.Add(11*time.Minute), agentEvent("claude-code", "tool.post", "Bash", "shell", "tu-b", map[string]any{"command": "ls"}), nil),
		event("s4", "other", t0.Add(12*time.Minute), files(agentEvent("claude-code", "tool.pre", "Read", "file", "tu-x", nil), fileOp("/repo/main.go", "read")), nil),
		// An event without a projection, as before the fill reaches it.
		{"session_id": "s1", "account_id": "acc", "hook_event_name": "PostToolUse", "tool_name": "Edit", "tool_input": session.Doc{"file_path": "/repo/raw.go"}, "created_at": t0.Add(13 * time.Minute)},
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	paths := func(q session.FileQuery) []string {
		var out []string
		for _, r := range ok(s.FileEvents(ctx, q)) {
			out = append(out, r.Kind+":"+r.Tool+":"+r.Op+":"+r.Path)
		}
		return out
	}
	eq(t, "every file row, newest first", paths(session.FileQuery{AccountID: "acc", Limit: 20}), []string{
		"tool.post:Edit:edit:/repo/other.go",
		"tool.post:Write:write:/repo/unmeasured.go",
		"tool.post:apply_patch:move:new.go",
		"tool.pre:Read:list:/repo/README.md",
		"tool.post:apply_patch:edit:a.go", "tool.post:apply_patch:write:b.go", "tool.post:apply_patch:delete:c.go",
		"tool.post:Edit:edit:/repo/main.go",
		"tool.pre:Read:read:/repo/main.go",
	})
	eq(t, "path regex is case-insensitive", paths(session.FileQuery{AccountID: "acc", PathRe: "MAIN\\.go$", Limit: 10}),
		[]string{"tool.post:Edit:edit:/repo/main.go", "tool.pre:Read:read:/repo/main.go"})
	eq(t, "only b.go", paths(session.FileQuery{AccountID: "acc", PathRe: "^b\\.", Limit: 10}), []string{"tool.post:apply_patch:write:b.go"})
	eq(t, "session scoping", paths(session.FileQuery{AccountID: "acc", SessionIDs: []string{"s2"}, Limit: 10}),
		[]string{"tool.post:apply_patch:move:new.go", "tool.pre:Read:list:/repo/README.md"})
	eq(t, "limit cuts inside an event's files", paths(session.FileQuery{AccountID: "acc", SessionIDs: []string{"s2", "s3"}, Limit: 3}),
		[]string{"tool.post:apply_patch:move:new.go", "tool.pre:Read:list:/repo/README.md", "tool.post:apply_patch:edit:a.go"})
	eq(t, "the other account's own rows", len(ok(s.FileEvents(ctx, session.FileQuery{AccountID: "other", Limit: 10}))), 1)

	// A Codex patch over three files gives each file its own lines, not the event's total.
	patch := ok(s.FileEvents(ctx, session.FileQuery{AccountID: "acc", SessionIDs: []string{"s3"}, Limit: 10}))
	at := t0.Add(3 * time.Minute)
	eq(t, "one row per patched file with its own lines", patch, []session.FileRow{
		{SessionID: "s3", Agent: "codex", Kind: "tool.post", Tool: "apply_patch", CallID: "call-patch", Path: "a.go", Op: "edit", LinesAdded: 2, LinesRemoved: 1, Span: "L1-L3", Language: "go", ArtifactType: "source", CreatedAt: at},
		{SessionID: "s3", Agent: "codex", Kind: "tool.post", Tool: "apply_patch", CallID: "call-patch", Path: "b.go", Op: "write", LinesAdded: 5, Span: "L1-L5", Language: "go", ArtifactType: "source", CreatedAt: at},
		{SessionID: "s3", Agent: "codex", Kind: "tool.post", Tool: "apply_patch", CallID: "call-patch", Path: "c.go", Op: "delete", LinesRemoved: 4, CreatedAt: at},
	})
	read := ok(s.FileEvents(ctx, session.FileQuery{AccountID: "acc", PathRe: "main", Limit: 10}))
	eq(t, "a read has no lines and a Claude Code edit has its own", read, []session.FileRow{
		{SessionID: "s1", Agent: "claude-code", Kind: "tool.post", Tool: "Edit", CallID: "tu-edit", Path: "/repo/main.go", Op: "edit", LinesAdded: 2, LinesRemoved: 1, Span: "L10-L12", Language: "go", ArtifactType: "source", CreatedAt: t0.Add(2 * time.Minute)},
		{SessionID: "s1", Agent: "claude-code", Kind: "tool.pre", Tool: "Read", CallID: "tu-read", Path: "/repo/main.go", Op: "read", Language: "go", ArtifactType: "source", CreatedAt: t0},
	})
	sub := ok(s.FileEvents(ctx, session.FileQuery{AccountID: "acc", PathRe: "README", Limit: 10}))
	eq(t, "a subagent's row", sub, []session.FileRow{{SessionID: "s2", AgentID: "ag-1", AgentType: "general-purpose", Agent: "claude-code", Kind: "tool.pre", Tool: "Read", CallID: "tu-sub", Path: "/repo/README.md", Op: "list", CreatedAt: t0.Add(4 * time.Minute)}})
	unmeasured := ok(s.FileEvents(ctx, session.FileQuery{AccountID: "acc", PathRe: "unmeasured|other", Limit: 10}))
	eq(t, "an unmeasured post gives one row with zero lines and no span", unmeasured, []session.FileRow{
		{SessionID: "s1", Agent: "claude-code", Kind: "tool.post", Tool: "Edit", CallID: "tu-o", Path: "/repo/other.go", Op: "edit", CreatedAt: t0.Add(9 * time.Minute)},
		{SessionID: "s1", Agent: "claude-code", Kind: "tool.post", Tool: "Write", CallID: "tu-w", Path: "/repo/unmeasured.go", Op: "write", CreatedAt: t0.Add(6 * time.Minute)},
	})
	mv := ok(s.FileEvents(ctx, session.FileQuery{AccountID: "acc", PathRe: "^new", Limit: 10}))
	eq(t, "a move keeps its source", mv[0].From, "old.go")
	multiEdit(t, s)
	if _, err := s.FileEvents(ctx, session.FileQuery{AccountID: "acc", PathRe: "(", Limit: 1}); err == nil {
		t.Error("FileEvents accepted an invalid regex")
	}
}

// multiEdit stores a Claude Code MultiEdit PostToolUse of two edits to one
// file, with its enrichments as the real enrichers write them, and expects
// one row for the file with the call's real totals: a file is a path.
func multiEdit(t *testing.T, s session.Store) {
	raw := session.Doc{"hook_event_name": "PostToolUse", "session_id": "sm", "tool_name": "MultiEdit", "tool_use_id": "tu-multi",
		"tool_input": map[string]any{"file_path": "/repo/multi.go", "edits": []any{
			map[string]any{"old_string": "a", "new_string": "b\nc"}, map[string]any{"old_string": "d\ne", "new_string": "f"}}}}
	stored := session.Doc{"session_id": "sm", "account_id": "multi", "created_at": t0, "hook_event_name": "PostToolUse",
		"tool_name": "MultiEdit", "tool_use_id": "tu-multi", "tool_input": raw["tool_input"],
		"agent_event": agentEvent("claude-code", "tool.post", "MultiEdit", "file", "tu-multi", nil)}
	stored["agent_event"].(map[string]any)["tool"].(map[string]any)["files"] = []any{fileOp("/repo/multi.go", "edit"), fileOp("/repo/multi.go", "edit")}
	enriched := session.Doc{}
	for _, e := range []session.Enricher{enrichers.EditDiffStatsV2, enrichers.FileTrackerV2} {
		if !e.Matches(raw) {
			continue
		}
		got, err := e.Enrich(ctx, raw, nil)
		must(t, err)
		// Round-trip through JSON, as a store decodes it.
		b, err := json.Marshal(got)
		must(t, err)
		var decoded session.Doc
		must(t, json.Unmarshal(b, &decoded))
		enriched[e.Name] = decoded
	}
	stored["enrichments"] = enriched
	must(t, s.InsertHookEvent(ctx, stored))
	rows := ok(s.FileEvents(ctx, session.FileQuery{AccountID: "multi", Limit: 10}))
	eq(t, "a MultiEdit of one file is one row with the call's totals", rows, []session.FileRow{
		{SessionID: "sm", Agent: "claude-code", Kind: "tool.post", Tool: "MultiEdit", CallID: "tu-multi", Path: "/repo/multi.go", Op: "edit",
			LinesAdded: 3, LinesRemoved: 3, CreatedAt: t0},
	})
}

func errorLines(t *testing.T, s session.Store) {
	flag := func(sid string, seq int, acc string, errType any) {
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl(sid, seq, "user", acc)}))
		var id any
		for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "error-flag", 0)) {
			if d["session_id"] == sid && num(d["seq"]) == seq {
				id = d["_id"]
			}
		}
		result := session.Doc{"is_error": errType != nil, "error_type": errType}
		must(t, s.SetEnrichment(ctx, "transcript_lines", id, "error-flag", result))
		time.Sleep(5 * time.Millisecond) // created_at orders the lines
	}
	flag("s1", 0, "acc", "tool_failure")
	flag("s1", 1, "acc", nil)
	flag("s1", 2, "acc", "error_text")
	flag("s2", 0, "acc", "hook_error")
	flag("s3", 0, "other", "tool_failure")
	keys := func(q session.ErrorQuery) []string {
		var out []string
		for _, d := range ok(s.ErrorLines(ctx, q)) {
			sid, _ := d.String("session_id")
			typ, _ := d.Map("enrichments").Map("error-flag").String("error_type")
			out = append(out, fmt.Sprintf("%s/%d/%s", sid, num(d["seq"]), typ))
		}
		return out
	}
	eq(t, "errors only, newest first, own account", keys(session.ErrorQuery{AccountID: "acc", Limit: 10}),
		[]string{"s2/0/hook_error", "s1/2/error_text", "s1/0/tool_failure"})
	eq(t, "types", keys(session.ErrorQuery{AccountID: "acc", Types: []string{"tool_failure", "hook_error"}, Limit: 10}),
		[]string{"s2/0/hook_error", "s1/0/tool_failure"})
	eq(t, "session scoping", keys(session.ErrorQuery{AccountID: "acc", SessionIDs: []string{"s1"}, Limit: 1}), []string{"s1/2/error_text"})
	got := ok(s.ErrorLines(ctx, session.ErrorQuery{AccountID: "acc", Limit: 1}))[0]
	eq(t, "projection", sortedKeys(got), []string{"created_at", "enrichments", "line", "seq", "session_id"})
}

func activities(t *testing.T, s session.Store) {
	label := func(sid string, seq int, acc, kind string, enrich bool) {
		line := tl(sid, seq, "assistant", acc)
		line.Line = map[string]any{"type": "assistant", "timestamp": fmt.Sprintf("2026-10-14T10:00:%02dZ", seq), "cwd": "/w/" + sid, "message": "dropped"}
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{line}))
		if !enrich {
			return
		}
		var id any
		for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "activity-kind", 0)) {
			if d["session_id"] == sid && num(d["seq"]) == seq {
				id = d["_id"]
			}
		}
		result := session.Doc{"kind": kind, "label": kind, "detail": "d-" + kind, "tool_name": "", "tool_use_id": ""}
		must(t, s.SetEnrichment(ctx, "transcript_lines", id, "activity-kind", result))
		time.Sleep(5 * time.Millisecond) // created_at orders the lines
	}
	label("s1", 0, "acc", "user", true)
	label("s1", 1, "acc", "bash", true)
	label("s1", 2, "acc", "edit", false)
	label("s2", 0, "acc", "response", true)
	label("s3", 0, "other", "user", true)
	keys := func(q session.ActivityQuery) []string {
		var out []string
		for _, d := range ok(s.Activities(ctx, q)) {
			sid, _ := d.String("session_id")
			kind, _ := d.Map("enrichments").Map("activity-kind").String("kind")
			out = append(out, fmt.Sprintf("%s/%d/%s", sid, num(d["seq"]), kind))
		}
		return out
	}
	eq(t, "labelled lines only, newest first, own account", keys(session.ActivityQuery{AccountID: "acc", Limit: 10}),
		[]string{"s2/0/response", "s1/1/bash", "s1/0/user"})
	eq(t, "kinds", keys(session.ActivityQuery{AccountID: "acc", Kinds: []string{"user", "bash"}, Limit: 10}),
		[]string{"s1/1/bash", "s1/0/user"})
	eq(t, "session scoping and limit", keys(session.ActivityQuery{AccountID: "acc", SessionIDs: []string{"s1"}, Limit: 1}), []string{"s1/1/bash"})
	got := ok(s.Activities(ctx, session.ActivityQuery{AccountID: "acc", Limit: 1}))[0]
	eq(t, "projection", sortedKeys(got), []string{"created_at", "enrichments", "line", "seq", "session_id"})
	eq(t, "line keeps only its timestamp and cwd", sortedKeys(got.Map("line")), []string{"cwd", "timestamp"})
	eq(t, "cwd", got.Map("line")["cwd"], "/w/s2")
	eq(t, "timestamp", got.Map("line")["timestamp"], "2026-10-14T10:00:00Z")
	eq(t, "detail", got.Map("enrichments").Map("activity-kind")["detail"], "d-response")
	since := timeOf(t, got, "created_at")
	eq(t, "since", keys(session.ActivityQuery{AccountID: "acc", Since: since, Limit: 10}), []string{"s2/0/response"})
}

func rejectedToolUses(t *testing.T, s session.Store) {
	flag := func(sid string, seq int, acc string, rejected bool) {
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl(sid, seq, "user", acc)}))
		var id any
		for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "error-flag", 0)) {
			if d["session_id"] == sid && num(d["seq"]) == seq {
				id = d["_id"]
			}
		}
		result := session.Doc{"is_error": true, "error_type": "tool_failure"}
		if rejected {
			result["rejected"], result["rejection"], result["tool_use_id"] = true, "permission_denied", fmt.Sprintf("tu-%s-%d", sid, seq)
		}
		must(t, s.SetEnrichment(ctx, "transcript_lines", id, "error-flag", result))
		time.Sleep(5 * time.Millisecond)
	}
	flag("s1", 0, "acc", true)
	flag("s1", 1, "acc", false)
	flag("s2", 0, "acc", true)
	flag("s3", 0, "other", true)
	ids := func(q session.ActivityQuery) []string {
		var out []string
		for _, d := range ok(s.RejectedToolUses(ctx, q)) {
			id, _ := d.Map("enrichments").Map("error-flag").String("tool_use_id")
			out = append(out, id)
		}
		return out
	}
	eq(t, "rejected lines of the account, newest first", ids(session.ActivityQuery{AccountID: "acc", Limit: 10}), []string{"tu-s2-0", "tu-s1-0"})
	eq(t, "session scoping", ids(session.ActivityQuery{AccountID: "acc", SessionIDs: []string{"s1"}, Limit: 10}), []string{"tu-s1-0"})
	eq(t, "limit", ids(session.ActivityQuery{AccountID: "acc", Limit: 1}), []string{"tu-s2-0"})
	got := ok(s.RejectedToolUses(ctx, session.ActivityQuery{AccountID: "acc", Limit: 1}))[0]
	eq(t, "projection", sortedKeys(got), []string{"created_at", "enrichments", "seq", "session_id"})
	eq(t, "since", len(ids(session.ActivityQuery{AccountID: "acc", Since: timeOf(t, got, "created_at").Add(time.Second), Limit: 10})), 0)
}

func searchTranscripts(t *testing.T, s session.Store) {
	index := func(sid string, seq int, acc, text string) {
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl(sid, seq, "assistant", acc)}))
		var id any
		for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "search-text", 0)) {
			if d["session_id"] == sid && num(d["seq"]) == seq {
				id = d["_id"]
			}
		}
		must(t, s.SetEnrichment(ctx, "transcript_lines", id, "search-text", text))
	}
	index("s1", 0, "acc", "the oauth migration broke the oauth login flow")
	index("s1", 1, "acc", "oauth tokens were rotated today for the whole team")
	index("s2", 0, "acc", "unrelated build output from the compiler run")
	index("s3", 0, "other", "oauth migration notes from another account")
	index("s4", 0, "acc", "mcp__abacus__add {\"a\":2} from tool_search in pebbles.py")
	keys := func(q session.TextQuery) []string {
		var out []string
		for _, d := range ok(s.SearchTranscripts(ctx, q)) {
			sid, _ := d.String("session_id")
			out = append(out, fmt.Sprintf("%s/%d", sid, num(d["seq"])))
		}
		return out
	}
	eq(t, "best match first, own account only", keys(session.TextQuery{AccountID: "acc", Query: "oauth migration", Limit: 10}), []string{"s1/0", "s1/1"})
	eq(t, "case-insensitive", keys(session.TextQuery{AccountID: "acc", Query: "COMPILER", Limit: 10}), []string{"s2/0"})
	eq(t, "phrase", keys(session.TextQuery{AccountID: "acc", Query: `"oauth login"`, Limit: 10}), []string{"s1/0"})
	eq(t, "excluded word", keys(session.TextQuery{AccountID: "acc", Query: "oauth -tokens", Limit: 10}), []string{"s1/0"})
	eq(t, "a name with underscores is one word", keys(session.TextQuery{AccountID: "acc", Query: "mcp__abacus__add", Limit: 10}), []string{"s4/0"})
	eq(t, "a part of such a name is none", keys(session.TextQuery{AccountID: "acc", Query: "abacus", Limit: 10}), []string(nil))
	eq(t, "nor is it excluded by a part", keys(session.TextQuery{AccountID: "acc", Query: "pebbles.py -search", Limit: 10}), []string{"s4/0"})
	eq(t, "session scoping", keys(session.TextQuery{AccountID: "acc", Query: "oauth", SessionIDs: []string{"s2"}, Limit: 10}), []string(nil))
	eq(t, "limit", len(ok(s.SearchTranscripts(ctx, session.TextQuery{AccountID: "acc", Query: "oauth", Limit: 1}))), 1)
	eq(t, "empty query", len(ok(s.SearchTranscripts(ctx, session.TextQuery{AccountID: "acc", Query: "  ", Limit: 10}))), 0)
	got := ok(s.SearchTranscripts(ctx, session.TextQuery{AccountID: "acc", Query: "rotated", Limit: 1}))[0]
	eq(t, "projection", sortedKeys(got), []string{"created_at", "enrichments", "score", "seq", "session_id"})
	if score, isNum := got["score"].(float64); !isNum || score <= 0 {
		t.Errorf("score = %#v, want a positive float64", got["score"])
	}
	eq(t, "indexed text", got.Map("enrichments")["search-text"], "oauth tokens were rotated today for the whole team")
}

// usageResult has the shape of the usage enricher's result; a struct, as the
// enricher stores it, so a store must keep it readable by field.
type usageResult struct {
	Model                    string `json:"model" bson:"model"`
	MessageID                string `json:"message_id" bson:"message_id"`
	Day                      string `json:"day" bson:"day"`
	InputTokens              int64  `json:"input_tokens" bson:"input_tokens"`
	CacheCreationInputTokens int64  `json:"cache_creation_input_tokens" bson:"cache_creation_input_tokens"`
	CacheCreation1hTokens    int64  `json:"cache_creation_1h_tokens" bson:"cache_creation_1h_tokens"`
	CacheReadInputTokens     int64  `json:"cache_read_input_tokens" bson:"cache_read_input_tokens"`
	OutputTokens             int64  `json:"output_tokens" bson:"output_tokens"`
	ContextTokens            int64  `json:"context_tokens" bson:"context_tokens"`
}

func usageTotals(t *testing.T, s session.Store) {
	record := func(sid string, seq int, acc string, r usageResult) {
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl(sid, seq, "assistant", acc)}))
		var id any
		for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "usage", 0)) {
			if d["session_id"] == sid && num(d["seq"]) == seq {
				id = d["_id"]
			}
		}
		must(t, s.SetEnrichment(ctx, "transcript_lines", id, "usage", r))
	}
	const sonnet, haiku = "claude-sonnet-4-5", "claude-haiku-4-5"
	first := usageResult{Model: sonnet, MessageID: "m1", Day: "2026-10-01", InputTokens: 10, CacheCreationInputTokens: 100,
		CacheCreation1hTokens: 40, CacheReadInputTokens: 1000, OutputTokens: 5, ContextTokens: 1110}
	record("s1", 0, "acc", first)
	second := first // the next content block of the same message, with the final output count
	second.OutputTokens = 50
	record("s1", 1, "acc", second)
	record("s1", 2, "acc", usageResult{Model: haiku, MessageID: "m2", Day: "2026-10-02", InputTokens: 1, OutputTokens: 2, ContextTokens: 1})
	record("s2", 0, "acc", usageResult{Model: sonnet, MessageID: "m3", Day: "2026-10-02", InputTokens: 20, OutputTokens: 30, ContextTokens: 20})
	record("s3", 0, "other", usageResult{Model: sonnet, MessageID: "m4", Day: "2026-10-02", InputTokens: 999, OutputTokens: 999})
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s2", 1, "user", "acc")})) // no usage

	s1Sonnet := session.UsageTotal{Key: "s1", Model: sonnet, Messages: 1, InputTokens: 10, CacheCreationInputTokens: 100,
		CacheCreation1hTokens: 40, CacheReadInputTokens: 1000, OutputTokens: 50, PeakContextTokens: 1110}
	s1Haiku := session.UsageTotal{Key: "s1", Model: haiku, Messages: 1, InputTokens: 1, OutputTokens: 2, PeakContextTokens: 1}
	s2Sonnet := session.UsageTotal{Key: "s2", Model: sonnet, Messages: 1, InputTokens: 20, OutputTokens: 30, PeakContextTokens: 20}
	keyed := func(t session.UsageTotal, key string) session.UsageTotal { t.Key = key; return t }
	bySonnet := keyed(s1Sonnet, sonnet)
	bySonnet.Add(s2Sonnet)

	eq(t, "by session, each message once, own account", ok(s.UsageTotals(ctx, session.UsageQuery{AccountID: "acc"})),
		[]session.UsageTotal{s1Haiku, s1Sonnet, s2Sonnet})
	eq(t, "by model", ok(s.UsageTotals(ctx, session.UsageQuery{AccountID: "acc", GroupBy: session.UsageByModel})),
		[]session.UsageTotal{keyed(s1Haiku, haiku), bySonnet})
	eq(t, "by day", ok(s.UsageTotals(ctx, session.UsageQuery{AccountID: "acc", GroupBy: session.UsageByDay})),
		[]session.UsageTotal{keyed(s1Sonnet, "2026-10-01"), keyed(s1Haiku, "2026-10-02"), keyed(s2Sonnet, "2026-10-02")})
	eq(t, "since and until", ok(s.UsageTotals(ctx, session.UsageQuery{AccountID: "acc", GroupBy: session.UsageByModel, Since: "2026-10-02", Until: "2026-10-02"})),
		[]session.UsageTotal{keyed(s1Haiku, haiku), keyed(s2Sonnet, sonnet)})
	eq(t, "session scoping", ok(s.UsageTotals(ctx, session.UsageQuery{AccountID: "acc", SessionIDs: []string{"s2"}})),
		[]session.UsageTotal{s2Sonnet})
	eq(t, "nothing matches", len(ok(s.UsageTotals(ctx, session.UsageQuery{AccountID: "acc", Until: "2026-09-30"}))), 0)
	long := keyed(s1Sonnet, sonnet)
	long.LongPrompt = true
	eq(t, "split by prompt length", ok(s.UsageTotals(ctx, session.UsageQuery{AccountID: "acc", GroupBy: session.UsageByModel, LongPromptTokens: 1000})),
		[]session.UsageTotal{keyed(s1Haiku, haiku), keyed(s2Sonnet, sonnet), long})
}

func deleteSessions(t *testing.T, s session.Store) {
	seed := func(sid, acc, project string, lastSeen time.Time) {
		must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: acc, ProjectPath: project, LastSeen: lastSeen}))
		must(t, s.InsertHookEvent(ctx, bash(sid, acc, "make "+sid, lastSeen)))
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl(sid, 1, "user", acc)}))
		must(t, s.UpsertSubagentLine(ctx, sub(sid, "agent", 1, acc)))
		must(t, s.UpsertBlob(ctx, blob(sid, "tool-result", "r", "x", acc)))
	}
	seed("old", "acc", "/work/secret", t0)
	seed("new", "acc", "/work/secret", t0.Add(48*time.Hour))
	seed("keep", "acc", "/work/open", t0)
	seed("other", "other", "/work/secret", t0)
	gone := func(sid, acc string) bool {
		_, err := s.GetSession(ctx, acc, sid)
		return errors.Is(err, session.ErrNotFound) && ok(s.CountTranscriptLines(ctx, acc, sid)) == 0 &&
			len(ok(s.Blobs(ctx, acc, sid))) == 0 && len(ok(s.SubagentIDs(ctx, acc, sid))) == 0
	}
	if _, err := s.DeleteSessions(ctx, session.ForgetQuery{SessionIDs: []string{"old"}}); !errors.Is(err, session.ErrNoAccount) {
		t.Fatalf("DeleteSessions without an account = %v, want ErrNoAccount", err)
	}
	eq(t, "no criterion deletes nothing", ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc"})).Sessions, []string{})

	got := ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", ProjectPathRe: "SECRET", Before: t0.Add(time.Hour)}))
	eq(t, "project and age", got.Sessions, []string{"old"})
	eq(t, "documents of the session", got.Documents, int64(5))
	eq(t, "old is gone", gone("old", "acc"), true)
	eq(t, "new stays (too recent)", gone("new", "acc"), false)
	eq(t, "keep stays (another project)", gone("keep", "acc"), false)
	eq(t, "another account's session stays", gone("other", "other"), false)

	// By id: another account's id deletes nothing; lines without a session
	// record go too.
	eq(t, "another account's id", ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", SessionIDs: []string{"other"}})).Documents, int64(0))
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("orphan", 1, "user", "acc")}))
	got = ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", SessionIDs: []string{"new", "orphan"}}))
	eq(t, "by id", got.Documents, int64(6))
	eq(t, "new is gone", gone("new", "acc"), true)
	eq(t, "orphan lines are gone", ok(s.CountTranscriptLines(ctx, "acc", "orphan")), 0)
	if _, err := s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", ProjectPathRe: "("}); err == nil {
		t.Error("DeleteSessions accepted an invalid regex")
	}
}

// seedAged stores sessions s0..s<n-1> of the account (project /p/<id>),
// last seen an hour apart from t0, each with a hook event and a transcript line.
func seedAged(t *testing.T, s session.Store, acc string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		sid, at := fmt.Sprintf("s%d", i), t0.Add(time.Duration(i)*time.Hour)
		must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: acc, ProjectPath: "/p/" + sid, LastSeen: at}))
		must(t, s.InsertHookEvent(ctx, bash(sid, acc, "make "+sid, at)))
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl(sid, 1, "user", acc)}))
	}
}

func forgetWithLimit(t *testing.T, s session.Store) {
	seedAged(t, s, "acc", 5)
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "recent", AccountID: "acc", LastSeen: t0.Add(48 * time.Hour)}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "foreign", AccountID: "other", LastSeen: t0.Add(-time.Hour)}))
	q := session.ForgetQuery{AccountID: "acc", Before: t0.Add(5 * time.Hour), Limit: 2}
	for i, want := range []session.Forgotten{
		{Sessions: []string{"s0", "s1"}, Documents: 6, More: true},
		{Sessions: []string{"s2", "s3"}, Documents: 6, More: true},
		{Sessions: []string{"s4"}, Documents: 3},
		{Sessions: []string{}},
	} {
		eq(t, fmt.Sprintf("call %d", i+1), ok(s.DeleteSessions(ctx, q)), want)
	}
	_, err := s.GetSession(ctx, "acc", "recent")
	eq(t, "a recent session stays", err, nil)
	_, err = s.GetSession(ctx, "other", "foreign")
	eq(t, "another account's session stays", err, nil)

	// With a project path the limit applies as well.
	seedAged(t, s, "acc", 3)
	got := ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", ProjectPathRe: "^/p/", Limit: 2}))
	eq(t, "project path with a limit", got.Sessions, []string{"s0", "s1"})
	eq(t, "more by project path", got.More, true)
}

func forgetLimitZero(t *testing.T, s session.Store) {
	seedAged(t, s, "acc", 5)
	got := ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", Before: t0.Add(3 * time.Hour)}))
	eq(t, "every older session", got, session.Forgotten{Sessions: []string{"s0", "s1", "s2"}, Documents: 9})
	eq(t, "newer stay", len(ok(s.FindSessions(ctx, session.SessionQuery{AccountID: "acc"}))), 2)
	got = ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", SessionIDs: []string{"s3", "s4"}, Limit: 1}))
	eq(t, "a limit is ignored with ids alone", got.Sessions, []string{"s3", "s4"})
	eq(t, "nothing more", got.More, false)
}

func forgetOrphans(t *testing.T, s session.Store) {
	old, before, recent := t0, t0.Add(time.Hour), t0.Add(48*time.Hour)
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "live", AccountID: "acc", LastSeen: recent}))
	must(t, s.InsertHookEvent(ctx, bash("live", "acc", "make live", old)))
	must(t, s.InsertHookEvent(ctx, bash("sid-x", "acc", "make sid-x", old)))
	must(t, s.InsertHookEvent(ctx, bash("sid-new", "acc", "make sid-new", recent)))
	must(t, s.InsertHookEvent(ctx, bash("sid-y", "other", "make sid-y", old)))
	ok(s.InsertOtelEvents(ctx, []session.OtelEvent{
		otelEvent("sid-x", "acc", "p1", "api_request", 1, old),
		otelEvent("sid-z", "acc", "p2", "api_request", 1, old),
		otelEvent("sid-y", "other", "p3", "api_request", 1, old),
	}))
	digest := memoryEvent("", "acc", "day", "the day's digest", old)
	delete(digest, "session_id")
	// A client adapter's server refuses an event without a session id, so
	// it cannot hold such a digest; a store does.
	digestStored := s.InsertHookEvent(ctx, digest) == nil

	commands := func(acc string) []string {
		var out []string
		for _, d := range ok(s.BashEvents(ctx, session.CommandQuery{AccountID: acc, Limit: 50})) {
			out = append(out, d.Command)
		}
		sort.Strings(out)
		return out
	}
	otel := func(acc, sid string) int {
		return len(ok(s.OtelEvents(ctx, session.OtelQuery{AccountID: acc, SessionIDs: []string{sid}})))
	}

	got := ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", Before: before, Orphans: true, Limit: 1}))
	eq(t, "first batch, one orphan per collection", got.Sessions, []string{"sid-x"})
	eq(t, "first batch documents", got.Documents, int64(2))
	eq(t, "first batch has more", got.More, true)
	got = ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", Before: before, Orphans: true, Limit: 1}))
	eq(t, "second batch", got, session.Forgotten{Sessions: []string{"sid-z"}, Documents: 1})

	eq(t, "orphan otel events are gone", otel("acc", "sid-x")+otel("acc", "sid-z"), 0)
	eq(t, "kept hook events", commands("acc"), []string{"make live", "make sid-new"})
	if digestStored {
		eq(t, "the digest without a session id stays", len(ok(s.MemoryEvents(ctx, session.MemoryQuery{AccountID: "acc", Limit: 10}))), 1)
	}
	eq(t, "another account's orphans stay", commands("other"), []string{"make sid-y"})
	eq(t, "another account's orphan otel events stay", otel("other", "sid-y"), 1)
	_, err := s.GetSession(ctx, "acc", "live")
	eq(t, "the live session stays", err, nil)

	// Without Orphans the same query leaves orphans alone.
	must(t, s.InsertHookEvent(ctx, bash("sid-w", "acc", "make sid-w", old)))
	eq(t, "no orphans asked", ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", Before: before})).Documents, int64(0))
	eq(t, "orphan kept without Orphans", commands("acc"), []string{"make live", "make sid-new", "make sid-w"})
	// With a project path no capture is an orphan.
	eq(t, "no orphans with a project path", ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", ProjectPathRe: "w", Before: before, Orphans: true})).Documents, int64(0))
	// Orphans of the named ids only.
	got = ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", SessionIDs: []string{"sid-w", "live"}, Before: before, Orphans: true}))
	eq(t, "orphans of the named ids", got, session.Forgotten{Sessions: []string{"sid-w"}, Documents: 1})
}

func forgetOrphansWithoutBefore(t *testing.T, s session.Store) {
	eq(t, "orphans alone are no criterion", session.ForgetQuery{AccountID: "acc", Orphans: true, Limit: 3}.Empty(), true)
	must(t, s.InsertHookEvent(ctx, bash("sid-x", "acc", "make sid-x", t0)))
	eq(t, "nothing deleted", ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", Orphans: true})), session.Forgotten{Sessions: []string{}})
	eq(t, "the orphan stays", len(ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "acc", Limit: 10}))), 1)
}

func purgeContent(t *testing.T, s session.Store) {
	seed := func(sid, acc string) {
		must(t, s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: acc, ProjectPath: "/p/" + sid, LastSeen: t0}))
		must(t, s.SetSessionMeta(ctx, acc, sid, session.Doc{"title": "Fix the secret bug", "title_kind": "ai", "entrypoint": "cli"}))
		for _, ev := range []session.Doc{
			bash(sid, acc, "make "+sid, t0),
			{"session_id": sid, "account_id": acc, "hook_event_name": "PostToolUse", "tool_name": "Edit", "tool_use_id": "e-" + sid,
				"tool_input": session.Doc{"file_path": "/p/f.go", "old_string": "a", "new_string": "b"}, "tool_response": session.Doc{"ok": true}, "created_at": t0},
			{"session_id": sid, "account_id": acc, "hook_event_name": "UserPromptSubmit", "prompt": "fix the bug", "created_at": t0},
			{"session_id": sid, "account_id": acc, "hook_event_name": "Stop", "created_at": t0},
		} {
			must(t, s.InsertHookEvent(ctx, ev))
		}
		mem := memoryEvent(sid, acc, "entry", "remember "+sid, t0)
		mem["enrichments"] = session.Doc{"privacy-redact-memory": session.Doc{"redacted_text": "remember " + sid}}
		must(t, s.InsertHookEvent(ctx, mem))
		must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl(sid, 1, "user", acc), tl(sid, 2, "assistant", acc)}))
		must(t, s.UpsertSubagentLine(ctx, sub(sid, "agent", 1, acc)))
		must(t, s.UpsertBlob(ctx, blob(sid, "tool-result", "r", "x", acc)))
		ok(s.InsertOtelEvents(ctx, []session.OtelEvent{otelEvent(sid, acc, "p", "api_request", 1, t0)}))
	}
	seed("s1", "acc")
	seed("s2", "acc")
	seed("s3", "other")
	if _, err := s.PurgeContent(ctx, "", nil); !errors.Is(err, session.ErrNoAccount) {
		t.Fatalf("PurgeContent without an account = %v, want ErrNoAccount", err)
	}
	got := ok(s.PurgeContent(ctx, "acc", []string{"s1"}))
	eq(t, "deleted (2 lines, a subagent line, a blob)", got.Deleted, int64(4))
	eq(t, "stripped (bash, edit, prompt, memory)", got.Stripped, int64(4))

	eq(t, "titles removed", got.Sessions, int64(1))
	rec := ok(s.GetSession(ctx, "acc", "s1"))
	eq(t, "s1's title and entrypoint", []any{rec["title"], rec["title_kind"], rec["entrypoint"], rec["project_path"]}, []any{nil, nil, "cli", "/p/s1"})
	eq(t, "s2 keeps its title", ok(s.GetSession(ctx, "acc", "s2"))["title"], "Fix the secret bug")
	eq(t, "s1's transcript lines", ok(s.CountTranscriptLines(ctx, "acc", "s1")), 0)
	eq(t, "s1's blobs", len(ok(s.Blobs(ctx, "acc", "s1"))), 0)
	eq(t, "s1's subagents", len(ok(s.SubagentIDs(ctx, "acc", "s1"))), 0)
	eq(t, "s1's otel events stay", len(ok(s.OtelEvents(ctx, session.OtelQuery{AccountID: "acc", SessionIDs: []string{"s1"}}))), 1)
	byName := map[string]session.Doc{}
	events := docList(t, ok(s.FullSession(ctx, "acc", "s1")), "hook_events")
	eq(t, "s1's hook events stay", len(events), 5)
	for _, ev := range events {
		name, _ := ev.String("hook_event_name")
		if name == "" {
			name, _ = ev.String("tool_name")
		}
		byName[name] = ev
		for _, f := range session.HookContentFields {
			if hasKey(ev, f) {
				t.Errorf("%s still has %s: %v", name, f, ev)
			}
		}
	}
	eq(t, "bash tool_input", hasKey(byName["Bash"], "tool_input"), false)
	eq(t, "edit tool_input", byName["PostToolUse"].Map("tool_input"), session.Doc{"file_path": "/p/f.go"})
	eq(t, "edit tool_use_id", byName["PostToolUse"]["tool_use_id"], "e-s1")
	eq(t, "memory text", byName[session.MemoryEventName].Map("memory")["text"], "")
	eq(t, "memory hash", byName[session.MemoryEventName].Map("memory")["hash"], "h-acc-remember s1")
	eq(t, "memory redaction", hasKey(byName[session.MemoryEventName].Map("enrichments"), "privacy-redact-memory"), false)
	eq(t, "stop event", byName["Stop"] != nil, true)

	eq(t, "s2 is untouched", ok(s.CountTranscriptLines(ctx, "acc", "s2")), 2)
	eq(t, "s2's bash event is untouched", len(ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "acc", PatternRe: "make s2"}))), 1)
	eq(t, "another account is untouched", ok(s.CountTranscriptLines(ctx, "other", "s3")), 2)
	eq(t, "a second run changes nothing", ok(s.PurgeContent(ctx, "acc", []string{"s1"})), session.ContentPurged{})

	// No session ids: the whole account, a memory record of a session
	// without a session record included.
	must(t, s.InsertHookEvent(ctx, memoryEvent("loose", "acc", "recent", "loose memory", t0)))
	got = ok(s.PurgeContent(ctx, "acc", nil))
	eq(t, "the account's other session and the loose record", got, session.ContentPurged{Deleted: 4, Stripped: 5, Sessions: 1})
	for _, m := range ok(s.MemoryEvents(ctx, session.MemoryQuery{AccountID: "acc"})) {
		eq(t, "memory text after the account purge", m.Map("memory")["text"], "")
	}
	eq(t, "the other account's memory keeps its text", ok(s.MemoryEvents(ctx, session.MemoryQuery{AccountID: "other"}))[0].Map("memory")["text"], "remember s3")
	eq(t, "the other account's bash event stays", len(ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "other", PatternRe: "make"}))), 1)
}

func redactedField(t *testing.T, s session.Store) {
	l := tl("r", 1, "user", "acc")
	l.Redacted = []string{"api-key", "private"}
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{l, tl("r", 2, "user", "acc")}))
	lines := ok(s.TranscriptLines(ctx, session.LineQuery{AccountID: "acc", SessionID: "r", Limit: 10}))
	eq(t, "redacted line", strList(lines[0]["redacted"]), []string{"api-key", "private"})
	eq(t, "clean line has no redacted field", hasKey(lines[1], "redacted"), false)
	sl := sub("r", "agent", 1, "acc")
	sl.Redacted = []string{"jwt"}
	must(t, s.UpsertSubagentLine(ctx, sl))
	eq(t, "redacted subagent line", strList(ok(s.SubagentLines(ctx, "acc", "r", "agent"))[0]["redacted"]), []string{"jwt"})
	b := blob("r", "tool-result", "x", "masked", "acc")
	b.Redacted = []string{"aws-key"}
	must(t, s.UpsertBlob(ctx, b))
	eq(t, "redacted blob", strList(ok(s.Blobs(ctx, "acc", "r"))[0]["redacted"]), []string{"aws-key"})
}

// embedLine stores a transcript line with its search text and the
// embedding of vec under model (nil vec: no embedding).
func embedLine(t *testing.T, s session.Store, sid string, seq int, acc, model string, vec []float32) {
	t.Helper()
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl(sid, seq, "user", acc)}))
	var id any
	for _, d := range ok(s.Unenriched(ctx, "transcript_lines", session.EmbeddingName, 0)) {
		if d["session_id"] == sid && num(d["seq"]) == seq {
			id = d["_id"]
		}
	}
	must(t, s.SetEnrichment(ctx, "transcript_lines", id, "search-text", fmt.Sprintf("text of %s/%d", sid, seq)))
	if vec != nil {
		must(t, s.SetEnrichment(ctx, "transcript_lines", id, session.EmbeddingName, session.Quantize(model, vec)))
	}
}

func vectorKeys(t *testing.T, s session.Store, q session.VectorQuery) []string {
	t.Helper()
	out := []string{}
	for _, d := range ok(s.SearchVectors(ctx, q)) {
		sid, _ := d.String("session_id")
		out = append(out, fmt.Sprintf("%s/%d", sid, num(d["seq"])))
	}
	return out
}

func searchVectorsRanks(t *testing.T, s session.Store) {
	embedLine(t, s, "s1", 0, "acc", "m", []float32{1, 0, 0})
	embedLine(t, s, "s1", 1, "acc", "m", []float32{0.6, 0.8, 0})
	embedLine(t, s, "s1", 2, "acc", "m", []float32{0, 0, 1})
	embedLine(t, s, "s2", 0, "acc", "m", []float32{-1, 0, 0})
	q := session.VectorQuery{AccountID: "acc", Model: "m", Vector: []float32{0.9, 0.1, 0}, Limit: 10}
	eq(t, "best first", vectorKeys(t, s, q), []string{"s1/0", "s1/1", "s1/2", "s2/0"})
	got := ok(s.SearchVectors(ctx, q))
	eq(t, "projection", sortedKeys(got[0]), []string{"created_at", "enrichments", "score", "seq", "session_id"})
	eq(t, "search text carried", got[0].Map("enrichments")["search-text"], "text of s1/0")
	timeOf(t, got[0], "created_at")
	first, _ := got[0]["score"].(float64)
	last, _ := got[3]["score"].(float64)
	if first < 0.98 || first > 1.0001 || last > -0.98 {
		t.Errorf("scores = %v .. %v, want cosine similarities near 0.99 and -0.99", first, last)
	}
	eq(t, "limit", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "m", Vector: []float32{0, 0, 1}, Limit: 1}), []string{"s1/2"})
	eq(t, "empty vector", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "m", Limit: 10}), []string{})
}

func searchVectorsPerAccount(t *testing.T, s session.Store) {
	embedLine(t, s, "s1", 0, "acc", "m", []float32{1, 0})
	embedLine(t, s, "s2", 0, "other", "m", []float32{1, 0})
	eq(t, "own account", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "m", Vector: []float32{1, 0}}), []string{"s1/0"})
	eq(t, "the other account", vectorKeys(t, s, session.VectorQuery{AccountID: "other", Model: "m", Vector: []float32{1, 0}}), []string{"s2/0"})
	eq(t, "an account with none", vectorKeys(t, s, session.VectorQuery{AccountID: "nobody", Model: "m", Vector: []float32{1, 0}}), []string{})
}

func searchVectorsSinceAndSessions(t *testing.T, s session.Store) {
	embedLine(t, s, "s1", 0, "acc", "m", []float32{1, 0})
	time.Sleep(10 * time.Millisecond)
	mid := time.Now()
	time.Sleep(10 * time.Millisecond)
	embedLine(t, s, "s1", 1, "acc", "m", []float32{1, 0.1})
	embedLine(t, s, "s2", 0, "acc", "m", []float32{1, 0.2})
	v := []float32{1, 0}
	eq(t, "since", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "m", Vector: v, Since: mid}), []string{"s1/1", "s2/0"})
	eq(t, "session ids", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "m", Vector: v, SessionIDs: []string{"s1"}}), []string{"s1/0", "s1/1"})
	eq(t, "both", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "m", Vector: v, SessionIDs: []string{"s1"}, Since: mid}), []string{"s1/1"})
}

func searchVectorsOtherModels(t *testing.T, s session.Store) {
	embedLine(t, s, "s1", 0, "acc", "m", []float32{1, 0})
	embedLine(t, s, "s1", 1, "acc", "", nil)
	embedLine(t, s, "s1", 2, "acc", "other-model", []float32{1, 0})
	embedLine(t, s, "s1", 3, "acc", "m", []float32{1, 0, 0})
	eq(t, "only this model's vectors of this length", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "m", Vector: []float32{1, 0}}), []string{"s1/0"})
	eq(t, "another model", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "other-model", Vector: []float32{1, 0}}), []string{"s1/2"})
}

func searchVectorsLimitCap(t *testing.T, s session.Store) {
	lines := make([]session.TranscriptLine, 0, 120)
	for i := range 120 {
		lines = append(lines, tl("s1", i, "user", "acc"))
	}
	must(t, s.UpsertTranscriptLines(ctx, lines))
	for _, d := range ok(s.Unenriched(ctx, "transcript_lines", session.EmbeddingName, 0)) {
		must(t, s.SetEnrichment(ctx, "transcript_lines", d["_id"], session.EmbeddingName, session.Quantize("m", []float32{1, float32(num(d["seq"])) / 100})))
	}
	eq(t, "limit above the cap", len(ok(s.SearchVectors(ctx, session.VectorQuery{AccountID: "acc", Model: "m", Vector: []float32{1, 0}, Limit: 500}))), session.MaxVectorHits)
	eq(t, "limit 0 is the cap", len(ok(s.SearchVectors(ctx, session.VectorQuery{AccountID: "acc", Model: "m", Vector: []float32{1, 0}}))), session.MaxVectorHits)
	eq(t, "limit below the cap", len(ok(s.SearchVectors(ctx, session.VectorQuery{AccountID: "acc", Model: "m", Vector: []float32{1, 0}, Limit: 7}))), 7)
}

func forgetDropsVectors(t *testing.T, s session.Store) {
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s2", AccountID: "acc", LastSeen: t0}))
	embedLine(t, s, "s1", 0, "acc", "m", []float32{1, 0})
	embedLine(t, s, "s2", 0, "acc", "m", []float32{1, 0})
	ok(s.DeleteSessions(ctx, session.ForgetQuery{AccountID: "acc", SessionIDs: []string{"s1"}}))
	eq(t, "the forgotten session's vectors are gone", vectorKeys(t, s, session.VectorQuery{AccountID: "acc", Model: "m", Vector: []float32{1, 0}}), []string{"s2/0"})
}

// hour0 is the hour the aggregate cases are about.
var hour0 = time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)

// labelLine stores a line written at at (its line.timestamp) with an
// activity kind and, when errType is not empty, an error flag.
func labelLine(t *testing.T, s session.Store, sid string, seq int, acc string, at time.Time, kind, errType string) {
	t.Helper()
	line := tl(sid, seq, "assistant", acc)
	line.Line = map[string]any{"type": "assistant", "timestamp": at.UTC().Format("2006-01-02T15:04:05.000Z07:00")}
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{line}))
	var id any
	for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "activity-kind", 0)) {
		if d["session_id"] == sid && num(d["seq"]) == seq {
			id = d["_id"]
		}
	}
	must(t, s.SetEnrichment(ctx, "transcript_lines", id, "activity-kind", session.Doc{"kind": kind, "label": kind}))
	if errType != "" {
		must(t, s.SetEnrichment(ctx, "transcript_lines", id, "error-flag", session.Doc{"is_error": true, "error_type": errType}))
	}
}

func hourCountKeys(counts []session.HourCount) []string {
	out := []string{}
	for _, c := range counts {
		out = append(out, fmt.Sprintf("%s/%s=%d", c.Hour.UTC().Format("15:04"), c.Kind, c.Count))
	}
	return out
}

func hourlyCountsBoundaries(t *testing.T, s session.Store) {
	labelLine(t, s, "s1", 0, "acc", hour0, "user", "")
	labelLine(t, s, "s1", 1, "acc", hour0.Add(59*time.Minute+59*time.Second+999*time.Millisecond), "user", "tool_failure")
	labelLine(t, s, "s1", 2, "acc", hour0.Add(time.Hour), "user", "tool_failure")
	labelLine(t, s, "s1", 3, "acc", hour0.Add(time.Hour+time.Minute), "bash", "hook_error")
	// A line without a timestamp counts at its created_at, which is now.
	before := time.Now().UTC()
	must(t, s.UpsertTranscriptLines(ctx, []session.TranscriptLine{tl("s1", 4, "assistant", "acc")}))
	for _, d := range ok(s.Unenriched(ctx, "transcript_lines", "activity-kind", 0)) {
		must(t, s.SetEnrichment(ctx, "transcript_lines", d["_id"], "activity-kind", session.Doc{"kind": "response"}))
	}
	q := session.CountQuery{AccountID: "acc", Since: hour0, Until: hour0.Add(2 * time.Hour)}
	activity := ok(s.ActivityCounts(ctx, q))
	eq(t, "activity by hour and kind", hourCountKeys(activity), []string{"10:00/user=2", "11:00/bash=1", "11:00/user=1"})
	eq(t, "hours are UTC hour starts", activity[0].Hour.Equal(hour0), true)
	eq(t, "errors by hour and type", hourCountKeys(ok(s.ErrorCounts(ctx, q))), []string{"10:00/tool_failure=1", "11:00/hook_error=1", "11:00/tool_failure=1"})
	after := time.Now().UTC()
	recent := ok(s.ActivityCounts(ctx, session.CountQuery{AccountID: "acc", Since: before.Add(-time.Hour)}))
	if len(recent) != 1 || recent[0].Kind != "response" || recent[0].Count != 1 ||
		recent[0].Hour.Before(before.Truncate(time.Hour)) || recent[0].Hour.After(after.Truncate(time.Hour)) {
		t.Errorf("a line without a timestamp counts at created_at: %+v", recent)
	}
}

func hourlyAggregatesScoping(t *testing.T, s session.Store) {
	labelLine(t, s, "s1", 0, "acc", hour0.Add(30*time.Minute), "user", "error_text")
	labelLine(t, s, "s1", 1, "acc", hour0.Add(time.Hour), "user", "error_text")
	labelLine(t, s, "s2", 0, "other", hour0.Add(30*time.Minute), "user", "error_text")
	sample := func(acc string, at time.Time) {
		must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": acc, "hook_event_name": session.LimitsEventName, "created_at": at,
			"rate_limits": session.Doc{"five_hour": session.Doc{"used_percentage": 10.0}}}))
	}
	sample("acc", hour0.Add(30*time.Minute))
	sample("acc", hour0.Add(time.Hour))
	sample("other", hour0.Add(30*time.Minute))
	q := session.CountQuery{AccountID: "acc", Since: hour0, Until: hour0.Add(time.Hour)}
	eq(t, "own account, until exclusive", hourCountKeys(ok(s.ActivityCounts(ctx, q))), []string{"10:00/user=1"})
	eq(t, "errors too", hourCountKeys(ok(s.ErrorCounts(ctx, q))), []string{"10:00/error_text=1"})
	buckets := ok(s.LimitBuckets(ctx, q))
	eq(t, "limit buckets, own account, until exclusive", len(buckets), 1)
	if len(buckets) == 1 {
		eq(t, "one sample", buckets[0].Samples, int64(1))
	}
	eq(t, "no bounds", hourCountKeys(ok(s.ActivityCounts(ctx, session.CountQuery{AccountID: "acc"}))), []string{"10:00/user=1", "11:00/user=1"})
	eq(t, "the other account", hourCountKeys(ok(s.ErrorCounts(ctx, session.CountQuery{AccountID: "other"}))), []string{"10:00/error_text=1"})
}

func limitBuckets(t *testing.T, s session.Store) {
	sample := func(at time.Time, fields session.Doc) {
		ev := session.Doc{"session_id": "s1", "account_id": "acc", "hook_event_name": session.LimitsEventName, "created_at": at}
		for k, v := range fields {
			ev[k] = v
		}
		must(t, s.InsertHookEvent(ctx, ev))
	}
	sample(hour0, session.Doc{
		"rate_limits":    session.Doc{"five_hour": session.Doc{"used_percentage": 20.0}, "seven_day": session.Doc{"used_percentage": 5.0}},
		"context_window": session.Doc{"used_percentage": 40.0}, "cost": session.Doc{"total_cost_usd": 0.5},
	})
	sample(hour0.Add(59*time.Minute+59*time.Second+999*time.Millisecond), session.Doc{
		"rate_limits":    session.Doc{"five_hour": session.Doc{"used_percentage": 35.5}},
		"context_window": session.Doc{"used_percentage": 12.0}, "cost": session.Doc{"total_cost_usd": 1.25},
	})
	sample(hour0.Add(time.Hour), session.Doc{"cost": session.Doc{"total_cost_usd": 2}})
	// Another event of the hour is not a sample.
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "hook_event_name": "Stop", "created_at": hour0}))
	got := ok(s.LimitBuckets(ctx, session.CountQuery{AccountID: "acc", Since: hour0}))
	want := []session.LimitBucket{
		{Hour: hour0, FiveHourMax: 35.5, SevenDayMax: 5, ContextMax: 40, CostUSDMax: 1.25, Samples: 2},
		{Hour: hour0.Add(time.Hour), FiveHourMax: -1, SevenDayMax: -1, ContextMax: -1, CostUSDMax: 2, Samples: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("buckets = %+v", got)
	}
	for i := range want {
		got[i].Hour = got[i].Hour.UTC()
		eq(t, fmt.Sprintf("bucket %d", i), got[i], want[i])
	}
}

func hourlyAggregatesEmpty(t *testing.T, s session.Store) {
	activity := ok(s.ActivityCounts(ctx, session.CountQuery{AccountID: "acc"}))
	errs := ok(s.ErrorCounts(ctx, session.CountQuery{AccountID: "acc"}))
	limits := ok(s.LimitBuckets(ctx, session.CountQuery{AccountID: "acc"}))
	if activity == nil || errs == nil || limits == nil || len(activity)+len(errs)+len(limits) != 0 {
		t.Errorf("empty aggregates = %#v %#v %#v, want [] each", activity, errs, limits)
	}
}

// nativeMemory is a native memory record (session/memory) as the memory
// service stores it.
func nativeMemory(acc, id, kind, project, text string, private bool, at time.Time) session.Doc {
	return session.Doc{
		"account_id": acc, "hook_event_name": session.MemoryEventName, "cwd": "/p", "created_at": at,
		"memory": session.Doc{"id": id, "kind": kind, "project": project, "text": text, "hash": "h-" + acc + "-" + id + "-" + text, "private": private},
	}
}

func memoryTexts(t *testing.T, s session.Store, q session.MemoryQuery) []string {
	t.Helper()
	var out []string
	for _, d := range ok(s.MemoryEvents(ctx, q)) {
		out = append(out, d.Map("memory")["text"].(string))
	}
	return out
}

func memoryByProjectAndRange(t *testing.T, s session.Store) {
	for _, ev := range []session.Doc{
		nativeMemory("acc", "memory-day/a/2026-01-01", "memory-day", "a", "day one of a", false, t0),
		nativeMemory("acc", "memory-day/a/2026-01-02", "memory-day", "a", "day two of a", false, t0.Add(24*time.Hour)),
		nativeMemory("acc", "memory-day/b/2026-01-02", "memory-day", "b", "day two of b", false, t0.Add(24*time.Hour+time.Minute)),
		nativeMemory("acc", "memory-pinned/a", "memory-pinned", "a", "pinned a", false, t0.Add(48*time.Hour)),
		nativeMemory("other", "memory-day/a/2026-01-01", "memory-day", "a", "foreign a", false, t0),
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	eq(t, "one project", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", Projects: []string{"a"}}),
		[]string{"pinned a", "day two of a", "day one of a"})
	eq(t, "two projects", len(memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", Projects: []string{"a", "b"}})), 4)
	eq(t, "project and kind", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", Projects: []string{"a"}, Kinds: []string{"memory-pinned"}}),
		[]string{"pinned a"})
	eq(t, "since is inclusive, until exclusive", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", Since: t0.Add(24 * time.Hour), Until: t0.Add(48 * time.Hour)}),
		[]string{"day two of b", "day two of a"})
	eq(t, "since alone", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", Since: t0.Add(48 * time.Hour)}), []string{"pinned a"})
	eq(t, "until alone", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", Until: t0.Add(time.Hour)}), []string{"day one of a"})
	eq(t, "by id", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", IDs: []string{"memory-day/a/2026-01-01", "memory-pinned/a"}}),
		[]string{"pinned a", "day one of a"})
	eq(t, "another account's ids are not listed", memoryTexts(t, s, session.MemoryQuery{AccountID: "other", Projects: []string{"a"}}), []string{"foreign a"})
}

func memoryPrivateHiddenUnlessAsked(t *testing.T, s session.Store) {
	must(t, s.InsertHookEvent(ctx, nativeMemory("acc", "memory-note/1", "memory-note", "a", "public note", false, t0)))
	must(t, s.InsertHookEvent(ctx, nativeMemory("acc", "memory-note/2", "memory-note", "a", "private note", true, t0.Add(time.Minute))))
	eq(t, "private hidden by default", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc"}), []string{"public note"})
	eq(t, "private hidden for an id query too", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", IDs: []string{"memory-note/2"}}), []string(nil))
	eq(t, "private listed when asked", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", IncludePrivate: true}), []string{"private note", "public note"})
}

func deleteMemoryByIDAndHash(t *testing.T, s session.Store) {
	for i, id := range []string{"memory-note/1", "memory-note/2", "memory-note/3", "memory-note/4"} {
		must(t, s.InsertHookEvent(ctx, nativeMemory("acc", id, "memory-note", "a", "note "+id, i == 3, t0.Add(time.Duration(i)*time.Minute))))
	}
	must(t, s.InsertHookEvent(ctx, memoryEvent("s1", "acc", "entry", "legacy entry", t0)))
	must(t, s.InsertHookEvent(ctx, bash("s1", "acc", "make", t0)))
	n := ok(s.DeleteMemory(ctx, session.MemoryDelete{AccountID: "acc", IDs: []string{"memory-note/1", "memory-note/4"}, Hashes: []string{"h-acc-memory-note/2-note memory-note/2", "h-acc-legacy entry"}}))
	eq(t, "deleted count (a private record and a legacy one included)", n, 4)
	eq(t, "what is left", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", IncludePrivate: true}), []string{"note memory-note/3"})
	eq(t, "nothing selected deletes nothing", ok(s.DeleteMemory(ctx, session.MemoryDelete{AccountID: "acc"})), 0)
	eq(t, "an unknown id deletes nothing", ok(s.DeleteMemory(ctx, session.MemoryDelete{AccountID: "acc", IDs: []string{"nope"}})), 0)
	eq(t, "other hook events stay", len(ok(s.BashEvents(ctx, session.CommandQuery{AccountID: "acc", Limit: 10}))), 1)
}

func deleteMemoryOtherAccountUntouched(t *testing.T, s session.Store) {
	mine := nativeMemory("acc", "memory-pinned/a", "memory-pinned", "a", "same", false, t0)
	theirs := nativeMemory("other", "memory-pinned/a", "memory-pinned", "a", "same", false, t0)
	theirs.Map("memory")["hash"] = mine.Map("memory")["hash"]
	must(t, s.InsertHookEvent(ctx, mine))
	must(t, s.InsertHookEvent(ctx, theirs))
	hash := mine.Map("memory")["hash"].(string)
	eq(t, "deleted", ok(s.DeleteMemory(ctx, session.MemoryDelete{AccountID: "acc", IDs: []string{"memory-pinned/a"}, Hashes: []string{hash}})), 1)
	eq(t, "mine is gone", len(memoryTexts(t, s, session.MemoryQuery{AccountID: "acc"})), 0)
	eq(t, "the other account's record with the same id and hash stays", memoryTexts(t, s, session.MemoryQuery{AccountID: "other"}), []string{"same"})
}

func deleteMemoryNoAccount(t *testing.T, s session.Store) {
	must(t, s.InsertHookEvent(ctx, nativeMemory("acc", "memory-note/1", "memory-note", "a", "kept", false, t0)))
	if _, err := s.DeleteMemory(ctx, session.MemoryDelete{IDs: []string{"memory-note/1"}}); !errors.Is(err, session.ErrNoAccount) {
		t.Fatalf("DeleteMemory without an account = %v, want ErrNoAccount", err)
	}
	eq(t, "nothing deleted", len(memoryTexts(t, s, session.MemoryQuery{AccountID: "acc"})), 1)
}

func legacyMemoryStillListed(t *testing.T, s session.Store) {
	must(t, s.InsertHookEvent(ctx, memoryEvent("s1", "acc", "entry", "## 09:15 | main\nlegacy work", t0)))
	must(t, s.InsertHookEvent(ctx, nativeMemory("acc", "memory-note/1", "memory-note", "a", "native work", false, t0.Add(time.Minute))))
	eq(t, "legacy kinds", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", Kinds: []string{"entry", "day", "recent", "archive", "handoff", "identity"}}),
		[]string{"## 09:15 | main\nlegacy work"})
	eq(t, "both listed without filters", len(memoryTexts(t, s, session.MemoryQuery{AccountID: "acc"})), 2)
	eq(t, "a project filter leaves the legacy record out (it has no project)", memoryTexts(t, s, session.MemoryQuery{AccountID: "acc", Projects: []string{"a"}}), []string{"native work"})
}

// fillStore skips the case on a client adapter, which has no route for the
// agent_event fill (the remote store's own test pins its ErrUnsupported).
func fillStore(t *testing.T, s session.Store) {
	t.Helper()
	if _, err := s.HookEventsWithout(ctx, "agent_event", nil, 1); errors.Is(err, session.ErrUnsupported) {
		t.Skip("a client adapter: the fill runs where the store is local")
	}
}

func agentEventSessions(t *testing.T, s session.Store) {
	fillStore(t, s)
	codex := session.Doc{"v": 1, "agent": "codex", "kind": "tool.post"}
	claude := session.Doc{"v": 1, "agent": "claude-code", "kind": "tool.post"}
	for _, ev := range []session.Doc{
		{"session_id": "s2", "account_id": "acc", "agent_event": codex},
		{"session_id": "s1", "account_id": "acc", "agent_event": codex},
		{"session_id": "s2", "account_id": "acc", "agent_event": codex}, // the same session again
		{"session_id": "s2", "account_id": "other", "agent_event": codex},
		{"session_id": "cc", "account_id": "acc", "agent_event": claude},
		{"session_id": "s3", "account_id": "acc"},                         // no projection and no agent named
		{"session_id": "s4", "account_id": "acc", "clued_agent": "codex"}, // named by the hook, not filled yet
		{"account_id": "acc", "agent_event": codex},                       // no session
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	eq(t, "codex sessions", ok(s.AgentEventSessions(ctx, "codex")), []session.SessionRef{
		{AccountID: "acc", SessionID: "s1"}, {AccountID: "acc", SessionID: "s2"}, {AccountID: "acc", SessionID: "s4"}, {AccountID: "other", SessionID: "s2"},
	})
	eq(t, "claude-code sessions", ok(s.AgentEventSessions(ctx, "claude-code")), []session.SessionRef{{AccountID: "acc", SessionID: "cc"}})
	eq(t, "an agent without events", ok(s.AgentEventSessions(ctx, "cursor")), []session.SessionRef{})
}

func hasHookEvent(t *testing.T, s session.Store) {
	fillStore(t, s)
	for _, ev := range []session.Doc{
		{"session_id": "s1", "account_id": "acc", "clued_agent": "codex"},
		{"session_id": "s2", "clued_agent": "codex"}, // from the write-ahead log of a hook
		{"session_id": "s3", "account_id": "other", "clued_agent": "codex"},
		{"session_id": "s4", "account_id": "acc", "hook_event_name": session.LimitsEventName}, // clued's own
		{"session_id": "s5", "account_id": "acc", "clued_agent": "claude-code"},
		{"session_id": "s7", "account_id": "acc", "clued_agent": "codex", "hook_event_name": session.LimitsEventName}, // a sample of Codex
	} {
		must(t, s.InsertHookEvent(ctx, ev))
	}
	for id, want := range map[string]bool{"s1": true, "s2": true, "s3": false, "s4": false, "s5": false, "s6": false, "s7": false} {
		eq(t, "a hook event of "+id, ok(s.HasHookEvent(ctx, "acc", id, "codex")), want)
	}
}

func hookEventsWithoutPagesByID(t *testing.T, s session.Store) {
	fillStore(t, s)
	for i := 0; i < 5; i++ {
		ev := session.Doc{"session_id": "s1", "account_id": "acc", "hook_event_name": "PreToolUse", "n": i}
		if i == 1 || i == 3 {
			ev["agent_event"] = session.Doc{"v": 1, "agent": "claude-code", "kind": "other"}
		}
		must(t, s.InsertHookEvent(ctx, ev))
	}
	var pages [][]int
	var after any
	for range 5 {
		docs := ok(s.HookEventsWithout(ctx, "agent_event", after, 2))
		if len(docs) == 0 {
			break
		}
		for _, d := range docs {
			if d["_id"] == nil {
				t.Fatalf("document without _id: %#v", d)
			}
		}
		pages = append(pages, ints(docs, "n"))
		after = docs[len(docs)-1]["_id"]
	}
	eq(t, "pages of two in _id order", pages, [][]int{{0, 2}, {4}})
	eq(t, "one page holds all", ints(ok(s.HookEventsWithout(ctx, "agent_event", nil, 10)), "n"), []int{0, 2, 4})

	docs := ok(s.HookEventsWithout(ctx, "agent_event", nil, 1))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "n": 5}))
	eq(t, "an event stored after the walk passed is on a later page", ints(ok(s.HookEventsWithout(ctx, "agent_event", docs[0]["_id"], 10)), "n"), []int{2, 4, 5})

	eq(t, "the first write lands", ok(s.SetHookEventFieldIfAbsent(ctx, docs[0]["_id"], "agent_event", session.Doc{"v": 1, "kind": "other"})), true)
	eq(t, "a filled event leaves the scan", ints(ok(s.HookEventsWithout(ctx, "agent_event", nil, 10)), "n"), []int{2, 4, 5})
}

func setHookEventFieldIfAbsentWritesOnce(t *testing.T, s session.Store) {
	fillStore(t, s)
	must(t, s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: t0}))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "hook_event_name": "Stop"}))
	id := ok(s.HookEventsWithout(ctx, "agent_event", nil, 1))[0]["_id"]

	const writers = 8
	wrote := make([]bool, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w, err := s.SetHookEventFieldIfAbsent(ctx, id, "agent_event", session.Doc{"v": 1, "kind": "other", "writer": i})
			if err != nil {
				t.Errorf("writer %d: %v", i, err)
			}
			wrote[i] = w
		}()
	}
	wg.Wait()
	winner, n := -1, 0
	for i, w := range wrote {
		if w {
			winner, n = i, n+1
		}
	}
	eq(t, "exactly one writer reports a write", n, 1)

	events := docList(t, ok(s.FullSession(ctx, "acc", "s1")), "hook_events")
	eq(t, "one event", len(events), 1)
	eq(t, "the stored value is the winner's", num(events[0].Map("agent_event")["writer"]), winner)

	again, err := s.SetHookEventFieldIfAbsent(ctx, id, "agent_event", session.Doc{"v": 2})
	must(t, err)
	eq(t, "a later call writes nothing", again, false)
}

// malformedAgentEventIsRepaired: the scan (agent_event.v null or missing) and
// the set guard agree, so an agent_event without v is written over once and
// then leaves the scan.
func malformedAgentEventIsRepaired(t *testing.T, s session.Store) {
	fillStore(t, s)
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "n": 0, "agent_event": session.Doc{"agent": "claude-code"}}))
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "n": 1, "agent_event": nil}))
	docs := ok(s.HookEventsWithout(ctx, "agent_event", nil, 10))
	eq(t, "both malformed events are scanned", ints(docs, "n"), []int{0, 1})
	for _, d := range docs {
		eq(t, "the guard lets the repair through", ok(s.SetHookEventFieldIfAbsent(ctx, d["_id"], "agent_event", session.Doc{"v": 1, "kind": "other"})), true)
	}
	eq(t, "nothing is left to scan", len(ok(s.HookEventsWithout(ctx, "agent_event", nil, 10))), 0)
}

func hookEventFieldOperationsRefuseOtherFields(t *testing.T, s session.Store) {
	fillStore(t, s)
	must(t, s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc"}))
	id := ok(s.HookEventsWithout(ctx, "agent_event", nil, 1))[0]["_id"]
	for _, field := range []string{"", "enrichments", "hook_event_name", "agent_event.v", "_id"} {
		if _, err := s.HookEventsWithout(ctx, field, nil, 1); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", field)) {
			t.Errorf("HookEventsWithout(%q) = %v, want an error naming the field", field, err)
		}
		if w, err := s.SetHookEventFieldIfAbsent(ctx, id, field, "x"); err == nil || w || !strings.Contains(err.Error(), fmt.Sprintf("%q", field)) {
			t.Errorf("SetHookEventFieldIfAbsent(%q) = %v, %v, want false and an error naming the field", field, w, err)
		}
	}
}
