---
id: 0028-yf9
title: peers, budget and impact context reports
type: dsgn
status: pending
priority: "3"
created: "2026-12-19T01:05:21.825Z"
updated: "2026-12-19T01:05:21.825Z"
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
  plans:
    - ["0026-mah", "depends"]
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# peers, budget and impact context reports

## Summary

**Goal:** Three new built-in context templates: `peers` (which other agents are working in this repository now and which of their files overlap this one's), `budget` (how full the context window is, the five-hour and seven-day limits and what today cost) and `impact` (the symbols the branch changed and the callers it did not touch).

**Problem:** Parallel agents in one repository cannot see each other: two of them editing the same file find out at merge time. Whether to split work across agents or keep it in one session depends on the context fill and the usage limits, which the status line samples but no report shows. A branch that changes a function does not say who calls it, so a reviewer or an agent finishing the work has to search the callers by hand with the code tools.

**Approach:** Three new context sources with their rules in `session/query` (peers, budget) and a new code graph route `graph/impact` in `server/codeapi` (impact), adapters in `collect/sources/sessionsource` and `code/remotecode`, wiring in `collect/ctxsource`, and three built-in templates. After its latency over a clued server is measured, `peers` adds one line to the prime report when another agent is active.

---

# Part 1 — Design

## Current State

- Sources (`collect/ctxsource/sources.go`): env, clued, files, git, worktree, pr, stories, plans, session, memory, build, changes, touches, verify. Built-in templates: prime, git-brief, work, verify, review-brief.
- **Sessions and live state:** a session's `live_state` (working, waiting, ended) is kept by `session/livestate` from hook events; `last_seen` gives the hotness (hot: last 30 minutes). `session.SessionQuery` filters by `GitOriginRe`, `LiveStates` and `LastSeenFrom`. A session that crashed keeps `working` forever, so live state alone does not mean alive. A session's `git_branch` is the branch it started on.
- **File events:** `Store.FileEvents(FileQuery{PathRe, SessionIDs, Limit})` returns the file-tracker (PreToolUse of Read, Write, Edit, Glob, LS) and edit-diff-stats (PostToolUse) hook events with the absolute `tool_input.file_path`, projected without `agent_id`. Claude Code puts `agent_id` and `agent_type` on the input of a hook fired inside a subagent; hook events are stored whole, so the field is in the store but not in the projection. Subagents run inside their parent's session: the parallel agents of one session are not separate sessions.
- **Limits:** with `statusLine: true` (on for this machine) every status-line refresh posts a `LimitsSampled` event: `context_window` (`used_percentage`, `context_window_size`), `rate_limits.five_hour` and `.seven_day` (`used_percentage`, `resets_at` in Unix seconds; either may be absent), `cost.total_cost_usd` (the session's, as Claude Code counts it), `model`. `Service.Limits` reads them newest first.
- **Usage:** `Service.Usage(UsageArgs{GroupBy: day, Since})` totals tokens per day from the usage enricher and estimates cost from the price table; unpriced models are listed.
- **Code graph:** the routes under `…/code/graph/` (`search`, `symbol`, `neighbors`, `outline`, `context`) answer for a view (a session's worktree overlay over its branch and the base, or a branch ref), token-capped. Relations: callers, callees, references, implementations, imports, importers. `remotecode.Store` is the client; the MCP `code_*` tools use it in remote mode. Clued Cloud runs the graph. A changed symbol is found today only by an outline per file plus a neighbors call per symbol.
- **Current session:** the collector does not know it; `sessionsource.Current` takes the newest session whose cwd is the render directory, and `cli/context.go` reads `CLAUDE_SESSION_ID` for snapshots.

## Decisions

- **A peer is a live agent of the same repository: any other session of the git origin that is working or waiting and was seen in the last 30 minutes, and any subagent of any such session (this one included) whose file events in the last 30 minutes carry an `agent_id`.** — Agents launched with the Agent tool are subagents of one session, and they are the agents most likely to collide; whole sessions are the other case (two terminals, a cloud session). The 30-minute bound is the hot grade: it drops a session that crashed while working.
- **Peer files are compared by repository-relative path, with a path-segment suffix match.** — Agents in worktrees edit the same repository-relative paths under another directory. A file path is made relative to the session's project path when it lies under it; a session started in a subdirectory gives shorter relative paths, which the suffix match (`a/b.go` matches `x/a/b.go`) still pairs, as `touches` does.
- **An overlap is a peer's file that this agent edited in the window, or that `git status` reports changed in this worktree.** — The edits of the current session cover what the agent did; the worktree's changes cover what is uncommitted from before the session or done by hand.
- **The current session is `CLAUDE_SESSION_ID` when set, else the session id the hook input carries (`hook prime`), else the newest session whose cwd is the render directory.** — `peers` must leave the current session's own main thread out and `budget` must read its context fill; the same rule as snapshots, given to the sources as `Deps.SessionID`.
- **`budget` reads the newest sample of the current session for the context fill and the newest sample of the account in the last 6 hours that has `rate_limits` for the five-hour and seven-day limits, and today's estimated cost from `Usage`.** — Limits belong to the account, so any session's newest sample is the freshest reading; the context fill belongs to the session. `Usage` is computed from what was captured and covers every machine; Claude Code's `cost.total_cost_usd` is shown for the session only.
- **`impact` gets the changed symbols and their callers from one new server route, `POST graph/impact`, given the changed line ranges per file.** — An outline per file plus a neighbors call per symbol is 20 to 40 round trips over a clued server; the server has the graph locally and answers in one, token-capped like the other routes, and the same route backs the `code_impact` MCP tool.
- **The changed ranges are those of the working tree against the merge base (`git diff -U0 <merge-base>`), committed and uncommitted together.** — The session's code graph view is its synced worktree, which includes uncommitted files; diffing only `base...HEAD` would miss the work in progress the view already has.
- **Callers are listed only when they lie outside the changed files; callers inside them are counted.** — A caller in a file the branch already changes has been looked at; the ones elsewhere are what a reviewer has to check.
- **Rules: `peers` and `budget` are collected on every render (`Always`); `impact` is cached 60 seconds with the git fingerprint.** — Live state and limits change by the minute; the impact answer changes with the code and, more slowly, with the indexer.
- **`peers` joins the prime report as one `PEERS` section only when it has a peer, and only if its collection over Clued Cloud measures under 300 ms at the 95th percentile; `budget` and `impact` stay on demand.** — The warning is worth most at SessionStart, when a second agent is about to begin; the prime report has a per-source budget, and the earlier reports were kept out of prime until measured.

### Rejected alternatives

- **Use the session's `git_branch` to tell which branch a peer works on** — It is the branch the session started on. The report shows the worktree directory and says `started on <branch>`.
- **Count every working session as a peer, however old its `last_seen`** — A session killed mid-turn stays working; the 30-minute bound is the only sign it is alive.
- **Compute impact on the client with outline and neighbors calls** — Tens of round trips over a clued server for one render, each paying the token cap.
- **Use the OpenTelemetry events for cost** — They exist only in local mode with the OTLP receiver on; `Usage` works in both modes.
- **Suggest an action in `budget` (split the work, compact now)** — The thresholds are a judgement the agent and user make; the report states the numbers.

## Design

### Peers query (session/query/peers.go)

`(s *Service) Peers(ctx, PeersArgs{GitOrigin, Self string; Within time.Duration}) ([]Peer, error)`: one `FindSessions` store call (`GitOriginRe` the escaped, anchored origin; `LiveStates` working and waiting; `LastSeenFrom` now − Within, 30 minutes by default; limit 20) plus `Self`, and one `FileEvents` call over those session ids (limit 500). Events older than now − Within are dropped. Results are grouped by session and agent: one group for each session's main thread, keyed by session id, and one for each `agent_id`. Self's main thread is dropped, but Self's subagents are kept. `Peer{SessionID, AgentID, AgentType, Cwd, ProjectPath, StartedOn, LiveState string; LastSeen time.Time; Host string; Files []string; Edited int}`. Files are written or edited paths relative to the project path, newest first, at most 10; `Edited` counts all of them. Reads are left out. A peer with no edit is kept when its session is working. `FileEvents` projects `agent_id` and `agent_type` too, with the same change in the store port, `memsession`, `mongosession`, `sessiontest` and PROTOCOL.md. The query also returns Self's own edited relative paths in the window for the overlap.

### peers source and template

`ctxdata.Peers{Meta; Items []Peer; Within int}` with `Peer{…; Overlap []string}`. `sessionsource.Peers(ctx, cwd, self string, within)` resolves the git origin like `Bundle`. The source computes `Overlap` against Self's edits plus `gitprobe.Changed` paths, using the suffix match. `Deps.Peers` nil disables the source (`store disabled`).

`builtin/peers.tmpl` (maxChars 2000, sources [peers]):

```
other agents in this repository (active in the last 30 minutes):
  working  398e2f1b/ab12 general-purpose  ~/clued-wt-0191  last seen 2m ago
    edited: collect/ctxsource/touches.go, session/query/touches.go (+3)
    also changed here: collect/ctxsource/sources.go
  waiting  77c0d1e2  ~/clued (started on main)  last seen 12m ago, host dev
```

With no peers, the template prints `other agents: none active in the last 30 minutes`.

### Budget query, source and template

`(s *Service) Budget(ctx, BudgetArgs{SessionID string; DayStart time.Time}) (Budget, error)` makes three store calls. The current session's newest `LimitSamples` (limit 1) gives the context fill and model. The account's samples since now − 6h (limit 20) give the first with `rate_limits`. `Usage` with group `day` since `DayStart` (local midnight) gives today's cost. `ctxdata.Budget{Meta; Model string; ContextPct, ContextSize int; HasContext bool; ContextAt time.Time; FiveHour, SevenDay *LimitWindow{UsedPct int; ResetsAt time.Time}; LimitsAt time.Time; SessionCostUSD float64; HasSessionCost bool; TodayCostUSD float64; TodayPriced bool; TodayTokens int64; Unpriced []string}`. When no sample exists, the source is Fresh with every `Has` false. The template then says that `statusLine` is off.

`builtin/budget.tmpl` (maxChars 800, sources [budget]):

```
budget (claude-opus-5-5, sampled 2m ago):
  context   37% of 1M
  limits    5h 12% (resets 03:00) · 7d 40% (resets Dec 22)
  cost      this session $164.03 · today ~$212.40 (estimated)
```

### graph/impact route (server/codeapi)

`POST …/code/graph/impact` with body `ImpactBody{View *ViewBody; Files []ImpactFile{Path string; Ranges [][2]int; Deleted bool}; Relations []string; Limit, MaxTokens int; Cursor string}`. `Relations` defaults to callers, references and implementations, and accepts only those three. Each file is capped at 50 ranges and a body at 100 files (larger is a 400). For each file, the view's symbols whose span intersects a range are taken, keeping the innermost when nested. Then each changed symbol's incoming edges of the relations at depth 1 are read. Answer: `ImpactResult{Answer; Items []ImpactItem{Symbol SymbolLine; Callers []NeighborItem; InChanged int; More int}; Unindexed []string; Truncated bool; Next string}`. A caller whose file is among `Files` counts in `InChanged` and is not listed. Items are ordered exported symbols first, then by caller count. `Unindexed` lists paths that have no file node in the view (an unsupported language, not indexed yet). The route has the same token cap, cursor, view resolution, caller-owned-view check and errors as `neighbors`. `remotecode.Store.Impact` is its client, and PROTOCOL.md gets the route.

### impact source and template

`gitprobe.DiffRanges(ctx, base) ([]ctxdata.FileRanges, error)` runs `git diff -U0 --no-color --no-ext-diff -M -z <merge-base>` against the working tree. It parses the `@@ -a,b +c,d @@` headers into new-file ranges. A pure deletion becomes the one-line range at `c` (the place where lines went). A deleted file is `Deleted`. Only documents and files with a codeparse language are kept, at most 100 files. `Deps.Graph` (an `ImpactSource` interface, which `remotecode.Store` implements) is set only in remote mode. The view is `{SessionID: Deps.SessionID(), Ref: current branch}`, retried with the ref alone on `ErrUnknownSession`, as the code tools do. `ctxdata.Impact{Meta; Base, View string; Items []ImpactItem; Unindexed []string; Truncated bool}`. The source is disabled when there is no server (`needs a clued server with the code graph`), the server has no graph (`code graph not available`), or there is no base; HEAD at the base with a clean tree is Fresh and empty.

`builtin/impact.tmpl` (maxChars 3000, sources [impact, changes]):

```
changed symbols with callers outside the branch's files (base origin/main):
  func runDir  session/query/verify.go:266-289
    caller  Verification  session/query/verify.go:160  (in changed files: 1)
  method (*Store).Activities  session/memsession/memsession.go:1014-1046
    caller  query.(*Service).Verification  session/query/verify.go:111
    caller  query.(*Service).Activities  session/query/activities.go:84
not in the code graph: docs/context-templates.md
```

### PEERS in the prime report

A measurement first: `peers` is collected over Clued Cloud 50 times, and the 50th and 95th percentile of its duration go in the story's work log. If the 95th percentile is under 300 ms, `prime` adds a `PEERS` section after SESSION. The section appears only when there is a peer: one line per peer (state, id, directory, up to 3 files, overlap marked). Its source budget is 500 ms; past it, the section is left out, not filled with a sentinel. Otherwise prime is unchanged, and the work log records why.

### code_impact MCP tool

`code_impact` joins the code tools in `session/sessionmcp/code_tools.go`. It is listed only where they are (remote mode, after the graph probe succeeds). Arguments: `base` (default: the base the `changes` source uses), `paths` (optional: only these changed files), `relations`, `max_tokens` (default `CodeToolTokens`) and `cursor`. It runs `gitprobe.DiffRanges` in the working directory, posts `graph/impact` with the tool's view (`codeView`) and returns the items in the code tools' shape (`codeEdge` for callers), with the same unknown-session fallback to the ref. PROTOCOL.md and `docs/code-graph.md` list it.

### impact in review-brief

`review-brief` adds `impact` to its sources and an `impact:` block after `checks:`: at most 8 changed symbols with callers outside the changed files, up to 3 callers each, and `+N more`. The block is printed only when `impact` is Fresh. A disabled `impact` (local mode, no graph) prints nothing and is not named in the footer; an unavailable one is named, as for the other sources. maxChars rises from 6000 to what a real render of this repository's branch needs, at most 8000.

### Warning before an edit to a file another agent edited (hook peer-guard)

`mind-palace hook peer-guard` is registered once in `hooks/hooks.json` on PreToolUse with matcher `Write|Edit|MultiEdit|NotebookEdit`. It never denies: it prints bare hook JSON with `additionalContext`, or nothing, and always exits 0. From the hook input it takes `session_id`, `agent_id` (empty on the main thread), `cwd` and `tool_input.file_path`. It makes the path relative to the worktree's top level. Then it reads the repository's peers from a snapshot file, `<config dir>/peers/<project slug>.json` (0600, written with a temp file and rename). The snapshot is refreshed by one `Peers` query when it is older than 20 seconds. The lookup has a 400 ms budget; past it, the hook stays silent and leaves the snapshot as it was. A peer other than the editing agent itself (same session and agent id) whose files match the path by the suffix rule gives:

`clued: another agent edited collect/ctxsource/sources.go in the last 30 minutes: subagent ab12 (general-purpose) of session 398e2f1b, working in ~/clued-wt-0191. Check its changes before overwriting them.`

The rules live in `hookguard/peerguard.go`; `cli` only translates. A given agent is warned about a given file at most once in 10 minutes (state in the same folder). The config key `peerGuard` (default `true`, overridden by `CLUED_PEER_GUARD=off`) turns it off. It works in local mode, against the store directly, and in remote mode.

### Callers of deleted symbols

`graph/impact` also reports symbols the branch removed. For each changed file, it reads the file's outline in the base view (`codegraph.BaseView()`) as well as in the session's view; renamed files are read under their old path. A symbol in the base outline whose kind and qualified name are absent from the session view's outline is a deletion candidate. Its incoming edges are read in the base view, and only callers in files that are visible and unchanged in the session's view are kept: those still refer to a symbol that no longer exists. Such items carry `Deleted: true`. `ImpactFile` gains `OldPath`.

The base view is the default branch's tip, not the merge base, so a symbol the default branch added after the merge base would look deleted. To rule that out, `DiffRanges` also returns each file's removed lines (at most 500 per file), and the client keeps a deletion candidate only when its short name occurs in them. The `impact` source and `code_impact` share that filter, `ctxdata.FileRanges.Removed(name) bool`. The template marks these items `deleted`.

### Error Handling

Every new source follows the existing contract. A source that cannot work here returns a Disabled value with a sentinel and no error. A failure is an error: store failures through `storeSentinel`, git failures through `fallbackSentinel`, graph failures through a new `graphSentinel` (unreachable, unauthorized, not indexed). The template footer names the unavailable sources. `budget` with no samples is not an error. `impact` with paths outside the graph lists them as not in the graph and still answers for the rest. The `graph/impact` route answers 400 for more than 100 files, more than 50 ranges in a file, a range with start > end or start < 1, and an unknown relation.

### Edge Cases

- A crashed session still marked working and older than 30 minutes: not a peer.
- Hook events without `agent_id` (an older Claude Code): subagent edits fall into their session's group.
- The current session cannot be found: every live session of the origin is a peer, and the template says `(current session unknown)`.
- A peer on another machine: its paths are relative to its own project path, and the host is shown.
- A file renamed on the branch: the diff gives the new path for the changed ranges and the old path for the deleted symbols.
- Pure deletions and deleted files: the range is at the deletion point; a removed symbol is found in the base view and kept only when its name is in the removed lines.
- A symbol the default branch added after the merge base: absent from the removed lines, so not reported as deleted.
- `peer-guard` with no network or a slow store: silent after 400 ms; the snapshot stays as it was.
- `peer-guard` for the agent that made the earlier edit: no warning (same session and agent id).
- Symbols nested in a changed method (closures): the innermost symbol is kept.
- No `five_hour` window in a sample (plans without it): only `7d` is shown.
- A day with unpriced models: the cost says `estimated, N unpriced models`.
- `statusLine` off: `budget` says so and shows only today's cost.

## Considerations

- **Security:** The reports are data, not instructions, like every context template. `peers` shows other sessions of the same account only; host names and paths are already in the session records. `graph/impact` takes only paths and line numbers, runs under the caller's view and token, and refuses another account's session as `neighbors` does. The new projection fields (`agent_id`, `agent_type`) carry ids, not content. No new data reaches the context cache except `impact`'s symbol names, locations and counts, in the existing 0600 file.
- **Performance:** `peers` makes two store calls, `budget` three, and `impact` one graph call plus one `git diff`. None is warmed. Only `peers` may join prime, and only after the measurement. The `graph/impact` route reads one outline per file and one depth-1 neighbor set per changed symbol on the server. It is bounded by the file and range caps and the token cap.

## Testing

Tests by component:
- **Peers query:** against `memsession` with seeded sessions (working, waiting, ended, stale working, another origin, another account) and file events with and without `agent_id`. Covers grouping, Self's main thread dropped while its subagents are kept, relative paths, and the 30-minute bound.
- **Store conformance:** `sessiontest` checks the new projection fields. The MongoDB store runs it when `MIND_PALACE_TEST_MONGODB_URI` is set.
- **Budget query:** a session with and without samples, an account sample without `five_hour`, a day with unpriced models.
- **Overlap:** the suffix match and both overlap sources.
- **`graph/impact` route:** against `memgraph` with an indexed fixture covering nested symbols, callers inside and outside the changed files, unindexed paths, the caps and 400s, the token cap with a cursor, and another account's session. FalkorDB runs it when `MIND_PALACE_TEST_FALKORDB_URL` is set.
- **`DiffRanges`:** against temporary repositories with additions, pure deletions, a rename, a deleted file, a path with a space, and uncommitted changes.
- **Sources:** ctxsource tests with fakes for the disabled, unavailable and fresh values.
- **Templates:** golden renders of the three, and the built-in list in the loader test.
- **`code_impact`:** sessionmcp tests with a fake `CodeGraph`, covering the listing, the unknown-session fallback and the token cap.
- **review-brief impact block:** goldens with `impact` fresh, disabled and unavailable.
- **`peer-guard`:** hookguard tests for match, no match, self, a stale snapshot refreshed, the 400 ms budget, the 10-minute repeat suppression and the config switch; `plugin/` tests that the hook is registered once and prints valid hook JSON.
- **Deleted symbols:** route tests on memgraph with a base layer and a session overlay that removes a symbol, with a caller left in an unchanged file (listed) and one in a changed file (counted); a symbol added only on the base (filtered by the removed lines).
- **Real renders:** all three on this repository against Clued Cloud, after it is pinned to the release.

## Scope

**In scope:**

- The `peers`, `budget` and `impact` sources, their `ctxdata` types and `Deps.SessionID`
- `agent_id` and `agent_type` in the `FileEvents` projection
- The `graph/impact` route and its `remotecode` client
- The `peers`, `budget` and `impact` built-in templates
- A `PEERS` section in the prime report, if the measurement allows it
- `docs/context-templates.md`, `docs/code-graph.md`, PROTOCOL.md, README, `skills/clued-context/SKILL.md` and the `render_context` tool description
- A `code_impact` MCP tool over the new route
- An `impact` block in `review-brief`
- `hook peer-guard`: a warning before an edit to a file another agent edited
- The callers of symbols the branch deleted, in `graph/impact`, the `impact` report and `code_impact`

**Out of scope:**

- `budget` in the prime report — At SessionStart the context is empty and the limits change slowly; on demand is enough.
- Denying an edit that would overwrite a peer's work — A warning leaves the decision to the agent; a deny on a 30-minute-old edit would block legitimate follow-up work.

## Open Questions

- [x] Should a PreToolUse hook use `peers` to warn before an edit to a file another agent changed? Decided: yes, as `hook peer-guard`, a warning that never denies. — robbiebyrd
- [ ] Should `peer-guard`'s window be shorter than the report's 30 minutes? Decide from how often its warnings turn out stale. — robbiebyrd
