---
id: 0029-8t0
title: Implement the peers, budget and impact context reports
type: impl
status: pending
priority: "3"
created: "2026-12-19T01:06:35.037Z"
updated: "2026-12-19T01:06:35.037Z"
tags:
  - context
  - reports
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  specs:
    - docs/plans/0028-yf9-dsgn-peers-budget-and-impact-context-reports.md
  plans:
    - ["0028-yf9", "parent"]
progress:
  "1":
    status: pending
  "1.1":
    status: pending
  "1.2":
    status: pending
  "2":
    status: pending
  "2.1":
    status: pending
  "3":
    status: pending
  "3.1":
    status: pending
  "3.2":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
  "5.1":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Implement the peers, budget and impact context reports

## Summary

**Goal:** The `peers`, `budget` and `impact` templates render on this repository against Clued Cloud, and the prime report shows a PEERS section when another agent is active, if the measurement allows it.

**Problem:** See 0028-yf9: parallel agents cannot see each other, the context fill and limits are in no report, and a branch's changed symbols do not say who calls them.

**Approach:** Seven stories in three waves. Wave 1, in parallel: the peers query, the budget report, and the graph/impact route. Wave 2: the peers source and template, and the impact source and template. Wave 3: the docs, and the PEERS section in prime.

---

# Part 2 — Implementation

**Architecture:** Business rules live in `session/query` (`Peers`, `Budget`) and `server/codeapi` (`graph/impact`). Adapters live in `collect/sources/sessionsource` and `code/remotecode`. Sources are registered in `collect/ctxsource` and templates in `collect/ctxtmpl/builtin`. `Deps.SessionID` is added once, in the budget story, and the peers and impact sources build on it.

**Tech Stack:** Go 1.26; memsession and mongosession; memgraph and FalkorDB; text/template.

## Constraints

- Every new root field is in `ctxtmpl/uses.go` `rootTypes` (`TestRootTypesCoverTheRegistry`).
- A store port change passes `sessiontest` on memsession and, with `MIND_PALACE_TEST_MONGODB_URI`, mongosession; PROTOCOL.md changes in the same commit.
- The new route passes its tests on memgraph and, with `MIND_PALACE_TEST_FALKORDB_URL`, FalkorDB; parameterized queries only.
- `gofmt -l .` empty, `go vet ./...` silent, `go test -race ./...` green before each merge.
- Commits signed off with the Co-Authored-By trailer.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/session/query/peers.go` | create | Peers query |
| `mind-palace/session/query/budget.go` | create | Budget query |
| `mind-palace/session/store.go` | modify | FileEvents projects agent_id and agent_type |
| `mind-palace/session/memsession/memsession.go` | modify |  |
| `mind-palace/session/mongosession/mongosession.go` | modify |  |
| `mind-palace/session/sessiontest/sessiontest.go` | modify |  |
| `mind-palace/server/codeapi/impact.go` | create | POST graph/impact |
| `mind-palace/code/remotecode/graph.go` | modify | Store.Impact |
| `mind-palace/collect/gitprobe/gitprobe.go` | modify | DiffRanges |
| `mind-palace/collect/ctxdata/ctxdata.go` | modify | Peers, Budget, Impact |
| `mind-palace/collect/ctxsource/peers.go` | create |  |
| `mind-palace/collect/ctxsource/budget.go` | create |  |
| `mind-palace/collect/ctxsource/impact.go` | create |  |
| `mind-palace/collect/sources/sessionsource/sessionsource.go` | modify | Peers, Budget adapters |
| `mind-palace/collect/ctxtmpl/builtin/peers.tmpl` | create |  |
| `mind-palace/collect/ctxtmpl/builtin/budget.tmpl` | create |  |
| `mind-palace/collect/ctxtmpl/builtin/impact.tmpl` | create |  |
| `mind-palace/collect/prime/prime.go` | modify | PEERS section, if measured fast enough |
| `mind-palace/cli/context.go` | modify | wiring |
| `mind-palace/session/sessionmcp/sessionmcp.go` | modify | wiring |
| `PROTOCOL.md` | modify |  |
| `docs/context-templates.md` | modify |  |
| `docs/code-graph.md` | modify |  |

## Phase 1: Peers

### 1.1: Peers query and the agent_id projection

**Files:**
- Create: `mind-palace/session/query/peers.go`
- Create: `mind-palace/session/query/peers_test.go`
- Modify: `mind-palace/session/store.go`
- Modify: `mind-palace/session/memsession/memsession.go`
- Modify: `mind-palace/session/mongosession/mongosession.go`
- Modify: `mind-palace/session/sessiontest/sessiontest.go`
- Modify: `PROTOCOL.md`

**Depends on:** none

**Interfaces:**
- Produces: `query.PeersArgs{GitOrigin, Self string; Within time.Duration}`, `query.Peer{SessionID, AgentID, AgentType, Cwd, ProjectPath, StartedOn, LiveState string; LastSeen time.Time; Host string; Files []string; Edited int}`, `(s *Service) Peers(ctx, PeersArgs) (PeersResult{Items []Peer; SelfFiles []string}, error)`

- [ ] **Step 1: Confirm agent_id is on captured hook events** — Read a stored PreToolUse event of a subagent call (MongoDB at 27031 with a fresh capture, or the cloud via `get_full_session`) and record in the work log whether `agent_id` and `agent_type` are present. If they are absent, grouping by agent becomes a no-op and the story says so.
- [ ] **Step 2: Failing sessiontest case** — In `fileEvents`, store events with `agent_id`/`agent_type` and assert both appear in the projection.
- [ ] **Step 3: Project agent_id and agent_type** — In `store.go` doc, `memsession`, `mongosession` and the PROTOCOL.md `POST /file-events` row.
- [ ] **Step 4: Failing Peers tests** — Seed sessions: working s1, waiting s2, ended s3, working stale s4 (last seen 2h ago), another origin s5, another account f1, and Self. Seed events: edits by s1, by s2, by a subagent `a1` of Self, by Self's main thread, and reads. Assert: s1, s2 and Self/a1 are peers; s3, s4, s5, f1 and Self's main thread are not; reads are not files; paths are relative to the project path; Files are newest first with at most 10, and Edited counts them all; SelfFiles holds Self's main-thread edits.
- [ ] **Step 5: Implement Peers** — Two store calls: FindSessions (anchored, escaped origin; LiveStates working and waiting; LastSeenFrom), then FileEvents for those ids plus Self (limit 500).
- [ ] **Step 6: Run the query and store tests** — `go test -race ./session/... && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27031 go test -race ./session/mongosession/ ./session/query/`

### 1.2: peers source and template

**Files:**
- Create: `mind-palace/collect/ctxsource/peers.go`
- Create: `mind-palace/collect/ctxsource/peers_test.go`
- Create: `mind-palace/collect/ctxtmpl/builtin/peers.tmpl`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/ctxsource/source.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/sources/sessionsource/sessionsource.go`
- Modify: `mind-palace/collect/ctxtmpl/uses.go`
- Modify: `mind-palace/collect/ctxtmpl/load_test.go`
- Modify: `mind-palace/collect/prime/ports.go`
- Modify: `mind-palace/cli/context.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`

**Depends on:** 1.1, 2.1

**Interfaces:**
- Consumes: `Service.Peers` (1.1), `Deps.SessionID` (2.1)
- Produces: `ctxdata.Peers{Meta; Items []Peer; Within int}`, `ctxsource.PeerSource` (`Peers(ctx, cwd, self string, within time.Duration) ([]ctxdata.Peer, []string, error)`), source `peers` (field `Peers`, Rule Always)

- [ ] **Step 1: Failing overlap tests** — Test `overlap(peerFiles, selfFiles, changed []string) []string` for the path-segment suffix match (`a/b.go` matches `x/a/b.go`; `b.go` does not match `ab.go`), with overlap from Self's edits and from `git status` changes.
- [ ] **Step 2: Source with Disabled and Fresh cases** — With a nil `Deps.Peers` the source is disabled with `store disabled`; a store error is unavailable; with no self id the output is marked `SelfUnknown`.
- [ ] **Step 3: Template and golden** — `peers.tmpl` as in 0028-yf9, with no peers giving `other agents: none active in the last 30 minutes`. Golden tests for peers present, none, and the source disabled.
- [ ] **Step 4: Wire it in cli/context.go and sessionmcp** — `c.Peers = src`, next to `c.Touches`.
- [ ] **Step 5: Run collect and cli tests** — `go test -race ./collect/... ./cli/ ./session/sessionmcp/`

## Phase 2: Budget

### 2.1: Budget query, source, template and Deps.SessionID

**Files:**
- Create: `mind-palace/session/query/budget.go`
- Create: `mind-palace/session/query/budget_test.go`
- Create: `mind-palace/collect/ctxsource/budget.go`
- Create: `mind-palace/collect/ctxsource/budget_test.go`
- Create: `mind-palace/collect/ctxtmpl/builtin/budget.tmpl`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/ctxsource/source.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/sources/sessionsource/sessionsource.go`
- Modify: `mind-palace/collect/ctxtmpl/uses.go`
- Modify: `mind-palace/collect/ctxtmpl/load_test.go`
- Modify: `mind-palace/collect/prime/ports.go`
- Modify: `mind-palace/collect/prime/prime.go`
- Modify: `mind-palace/cli/context.go`
- Modify: `mind-palace/cli/hook_prime.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`

**Depends on:** none

**Interfaces:**
- Produces: `Deps.SessionID func() string` (CLAUDE_SESSION_ID, else the hook input's session id, else empty; the sources fall back to the newest session in the render directory), `query.BudgetArgs{SessionID string; DayStart time.Time}`, `(s *Service) Budget(ctx, BudgetArgs) (Budget, error)`, `ctxdata.Budget` as in 0028-yf9, source `budget` (field `Budget`, Rule Always)

- [ ] **Step 1: Deps.SessionID with a test** — Thread the session id from `CLAUDE_SESSION_ID` and from `hook prime`'s input into `Deps.SessionID`, and add a test that a hook-prime collector sees the input's id.
- [ ] **Step 2: Failing Budget tests** — Seed LimitsSampled events: the session's newest with context 37% of 1M; an account sample 1h old with five_hour and seven_day; a newer one with only seven_day, which wins for 7d while 5h comes from the older; a sample 7h old, which is ignored. Seed usage lines for today with one unpriced model. Assert the fields, `TodayPriced` false and `Unpriced` listed. With no sample at all, every `Has` is false and there is no error.
- [ ] **Step 3: Implement Budget** — Three store calls: LimitSamples (session, limit 1), LimitSamples (account, since 6h, limit 20), and Usage (group day, since DayStart). For each window, take the newest sample that has it.
- [ ] **Step 4: Source, template and goldens** — `budget.tmpl` (maxChars 800) as in 0028-yf9; with no samples it prints `limits: no status-line samples (set statusLine: true in the clued config)`. Goldens for full, 7d only, and no samples.
- [ ] **Step 5: Wire and run** — `go test -race ./session/query/ ./collect/... ./cli/ ./session/sessionmcp/`

## Phase 3: Impact

### 3.1: graph/impact route and client

**Files:**
- Create: `mind-palace/server/codeapi/impact.go`
- Create: `mind-palace/server/codeapi/impact_test.go`
- Modify: `mind-palace/server/codeapi/graph.go`
- Modify: `mind-palace/code/remotecode/graph.go`
- Modify: `mind-palace/code/remotecode/remotecode_test.go`
- Modify: `PROTOCOL.md`

**Depends on:** none

**Interfaces:**
- Produces: `codeapi.ImpactBody`, `codeapi.ImpactFile{Path string; Ranges [][2]int; Deleted bool}`, `codeapi.ImpactItem{Symbol SymbolLine; Callers []NeighborItem; InChanged int; More int}`, `remotecode.ImpactResult{codeapi.Answer; Items []codeapi.ImpactItem; Unindexed []string; Truncated bool; Next string}`, `(*remotecode.Store).Impact(ctx, codeapi.ImpactBody) (ImpactResult, error)`

- [ ] **Step 1: Failing route tests on memgraph** — Use an indexed fixture of two Go files and one Python file. A range inside a method body yields the method, not its type; a range over a closure yields the closure. A caller in another file is listed, while a caller in a changed file is counted in InChanged. A Markdown path is Unindexed. There are 400s for 101 files, 51 ranges, start > end, start < 1 and relation `callees`. The token cap with a cursor continues the answer, and another account's session gets the `neighbors` refusal.
- [ ] **Step 2: Implement the route** — Reuse the `neighbors` view resolution, token accounting and cursor (tool `graph.impact`). Read the outline per file, intersect the ranges, keep the innermost symbol, then read the incoming relations at depth 1.
- [ ] **Step 3: Client and its httptest** — `remotecode.Store.Impact` posts to `graph/impact`; `ErrUnknownSession` is mapped as the other routes do.
- [ ] **Step 4: FalkorDB run when available** — `MIND_PALACE_TEST_FALKORDB_URL=redis://127.0.0.1:6379 go test -race ./server/codeapi/ ./codegraph/...`
- [ ] **Step 5: Run** — `go test -race ./server/codeapi/ ./code/remotecode/`

### 3.2: impact source and template

**Files:**
- Create: `mind-palace/collect/ctxsource/impact.go`
- Create: `mind-palace/collect/ctxsource/impact_test.go`
- Create: `mind-palace/collect/ctxtmpl/builtin/impact.tmpl`
- Modify: `mind-palace/collect/gitprobe/gitprobe.go`
- Modify: `mind-palace/collect/gitprobe/gitprobe_test.go`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/ctxsource/source.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/ctxtmpl/uses.go`
- Modify: `mind-palace/collect/ctxtmpl/load_test.go`
- Modify: `mind-palace/cli/context.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`

**Depends on:** 3.1, 2.1

**Interfaces:**
- Consumes: `remotecode.Store.Impact` (3.1), `Deps.SessionID` (2.1), `branchBase` (the changes source)
- Produces: `gitprobe.DiffRanges(ctx, base string) ([]ctxdata.FileRanges, error)`, `ctxsource.ImpactSource`, `Deps.Graph`, `ctxdata.Impact`, source `impact` (field `Impact`, MaxAge 60s with the git fingerprint)

- [ ] **Step 1: Failing DiffRanges tests** — Use temporary repositories covering added lines, a pure deletion (a range at the deletion point), a rename (new path only), a deleted file (`Deleted`), a path with a space, an uncommitted edit after a commit (both included), a binary file (skipped), and more than 100 files (capped).
- [ ] **Step 2: Implement DiffRanges** — Run `diff -U0 --no-color --no-ext-diff -M -z <merge-base>` and parse the hunk headers. Keep only files with a codeparse language or a document extension.
- [ ] **Step 3: Source tests with a fake graph** — Cover local mode (disabled, `needs a clued server with the code graph`), an unsupported server (disabled, `code graph not available`), unknown-session retry with the ref only, an unreachable server (unavailable via `graphSentinel`), and HEAD at the base with a clean tree (fresh, empty).
- [ ] **Step 4: Template and goldens** — `impact.tmpl` (maxChars 3000) as in 0028-yf9; goldens for items, none and disabled.
- [ ] **Step 5: Wire Deps.Graph in remote mode** — Wire it in `cli/context.go` and `sessionmcp`, using `remotecode.New(client, project slug)` as `codeGraph` does.
- [ ] **Step 6: Run** — `go test -race ./collect/... ./cli/ ./session/sessionmcp/`

## Phase 4: Documentation

- [ ] `docs/context-templates.md`: the `peers`, `budget` and `impact` sources and fields, their templates with example output, and the limits (subagent grouping needs `agent_id`; the 30-minute window; budget needs `statusLine`; impact needs a clued server with the graph and leaves out the callers of deleted symbols)
- [ ] `docs/code-graph.md` and PROTOCOL.md: the `graph/impact` route
- [ ] README, `skills/clued-context/SKILL.md` and the `render_context` description and fixture list the three templates
- [ ] Real renders of `peers`, `budget` and `impact` on this repository against Clued Cloud, after the cloud is pinned to the release, recorded in the work log

## Phase 5: PEERS in the prime report

### 5.1: Measure, then add PEERS or record why not

**Files:**
- Modify: `mind-palace/collect/prime/prime.go`
- Create: `mind-palace/collect/ctxtmpl/builtin/prime/105-peers.tmpl`
- Modify: `mind-palace/collect/ctxtmpl/builtin/prime/main.tmpl`
- Modify: `mind-palace/collect/prime/prime_test.go`

**Depends on:** 1.2

- [ ] **Step 1: Measure** — Collect `peers` 50 times against Clued Cloud with a release that serves the projection. Record the 50th and 95th percentile of the duration in the work log.
- [ ] **Step 2: Decide** — At or above 300 ms at the 95th percentile: stop, and record the numbers and the decision. Under it: continue.
- [ ] **Step 3: Failing prime tests** — A peer gives a `=== PEERS ===` section after SESSION, one line per peer with up to 3 files and an overlap mark. No peer gives no section. A source past its 500 ms budget gives no section and no sentinel.
- [ ] **Step 4: Implement and run** — `go test -race ./collect/... ./plugin/`

## Acceptance Criteria

- [ ] `mind-palace context render peers` lists the other live sessions and the running subagents of this repository with their files and overlaps, and prints the none line when there are none
- [ ] `mind-palace context render budget` shows the context fill, the 5h and 7d limits with reset times, and the session's and today's cost, or says `statusLine` is off
- [ ] `mind-palace context render impact` lists the branch's changed symbols with their callers outside the changed files, against Clued Cloud, and is disabled with a clear sentinel in local mode
- [ ] `POST graph/impact` passes its tests on memgraph (and FalkorDB when set) and is in PROTOCOL.md
- [ ] The prime report shows PEERS when a peer is active, or the work log of 5.1 records the measurement that kept it out
- [ ] `gofmt`, `go vet` and `go test -race ./...` pass, with and without `MIND_PALACE_TEST_MONGODB_URI`

## Self-Review

| Requirement | Delivered by |
|---|---|
| Peers: sessions and subagents, relative paths, overlap | 1.1, 1.2 |
| agent_id in the FileEvents projection | 1.1, Steps 2-3 |
| Current session id | 2.1, Step 1 |
| Budget: context, limits, cost | 2.1 |
| graph/impact route | 3.1 |
| DiffRanges and impact source | 3.2 |
| PEERS in prime, gated | 5.1 |
| Docs | Phase 4 |
**Residual risk:** If Claude Code does not put `agent_id` on subagent hook events, `peers` sees only whole sessions, which misses the parallel-subagent case that motivated it. 1.1 Step 1 checks this first. `impact` depends on the graph having indexed the session's view; a fresh branch may answer with most paths unindexed until code sync and the indexer catch up.

## Next Steps

1. Wave 1 in parallel: stories for 1.1, 2.1 and 3.1
2. Wave 2: 1.2 (after 1.1 and 2.1) and 3.2 (after 3.1 and 2.1)
3. Wave 3: Phase 4 and 5.1
