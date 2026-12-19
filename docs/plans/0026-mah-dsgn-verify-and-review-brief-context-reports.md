---
id: 0026-mah
title: verify and review-brief context reports
type: dsgn
status: complete
priority: "3"
created: "2026-12-18T23:00:55.663Z"
updated: "2026-12-19T00:03:09.247Z"
completed: "2026-12-19T00:03:09.247Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# verify and review-brief context reports

## Summary

**Goal:** Two new built-in context templates: `verify`, which says whether each build or test command last passed and whether code changed since, and `review-brief`, which says what a branch holds against its base and which captured sessions wrote it.

**Problem:** The context reports read 11 sources, and only `session` and `memory` come from captured data; `session` gives the model, state, times and recent commands. What the enrichers derive (tool results with exit codes, edits and their line counts, which session touched which file) is reachable only through MCP tools one call at a time. An agent resuming work cannot tell from any report whether the tests are green against the current code, and a pull request description is assembled by hand from `git log`, the stories and memory.

**Approach:** Three new context sources (`verify`, `changes`, `touches`) with their rules in `session/query` and `collect/gitprobe`, adapters in `collect/sources/sessionsource` and `docsource`, wiring in `collect/ctxsource`, and two built-in templates on top. Neither template joins the prime report in this plan.

---

# Part 1 — Design

## Current State

- Sources: `collect/ctxsource/sources.go` registers env, clued, files, git, worktree, pr, stories, plans, session, memory, build. The template root is a map keyed by each source's `Field`; a source used by no template is never collected.
- Built-in templates: `collect/ctxtmpl/builtin/` holds `prime/`, `git-brief.tmpl`, `work.tmpl`.
- Captured data available through `session/query`:
  - `Activities` returns the activity-kind timeline. A Bash call is kind `bash` with the command as `Detail` and a `ToolUseID`; its result line is kind `result` with `IsError` from the transcript's `tool_result` and the `tool-result-detail` enrichment (`exit_code`, `interrupted`) in `Result`. Edits are kind `edit` with the file's base name. Rejected calls are dropped.
  - `FileHistory` returns per session the files matching a path regex, operations, lines added and removed (edit-diff-stats), first and last touch, scoped by git origin or project path.
- `bash-outcome`'s `success` means only that nothing was written to stderr; it is not used here.
- A session's `git_branch` is set once, when the session is first seen (`SetGitInfoIfMissing`), so it is the branch the session started on, not the one it worked on.
- `gitprobe.Allowed` is the allow list of read-only git subcommands; `merge-base` is not on it.
- Subagent transcripts are stored apart (`SubagentLines`) and are not in the activity timeline.

## Decisions

- **Three new sources rather than new fields on `git` and `session`** — Each has its own freshness rule and fails alone: `changes` works when the session store is down, and `verify` never makes the `git` source slower. Existing cached values keep their shape, so `ctxcache.Schema` stays 2.
- **A check's status comes from the transcript's tool result: `is_error`, then `exit_code`, then `interrupted`** — That is what Claude Code reports for the call. `bash-outcome` only looks at stderr, which many passing tools write to.
- **A check whose output is piped, or that ends in `|| true` / `; true` / `|| :`, has status `masked`** — `go test ./... | tail -5` exits with tail's status, so reporting it as passed would be the exact false claim the report exists to catch.
- **A run is stale when, after it: a captured edit happened in an in-scope session, a file `git status` reports changed was modified (mtime), or HEAD moved by anything other than a commit (reflog)** — Captured edits cover the agents, mtimes cover hand edits and other tools, and the reflog covers checkout, pull, reset, rebase and merge, which change the code without an edit. A commit after a test run changes no code, so it does not make the run stale.
- **`verify` reads the sessions whose working directory is exactly the render directory or the repository's top level, from the last 7 days** — A run in another worktree tested other code. Matching on the session's `git_branch` would be wrong (it is the starting branch). A command that begins with `cd` to a directory outside the top level is skipped.
- **`touches` matches the branch's changed paths across every session of the git origin, edited after the merge base** — Agents in worktrees edit the same repository-relative paths under another directory, and their work is on the branch once merged. The merge base's commit time bounds out sessions that edited the same files for older work.
- **`verify` and `changes` are collected on every render (`Rule.Always`); `touches` is cached for 30 seconds with the git fingerprint and the session stamp** — Staleness depends on the worktree, which no fingerprint covers cheaply; `changes` is two git calls. `touches` is a store query whose answer changes only with new edits or a moved HEAD.
- **Neither template is added to the prime report, and no source is warmed** — `verify` costs about four store round trips and `touches` a FileHistory scan; over a clued server that does not fit the SessionStart budget without measurement. Both are for `render_context` and `context render` on demand.
- **The list of check commands is built in; no configuration key in this plan** — The common toolchains cover the repositories clued runs in today; a repository key (`context.verify.commands`) can follow once the built-in list proves the shape.

### Rejected alternatives

- **Use `bash-outcome` (stderr) for pass or fail** — Wrong for tools that log to stderr while passing, and blind to exit codes.
- **Filter `touches` by the session's `git_branch`** — It is the branch the session started on; today's session started on a feature branch and ended on main.
- **Parse test output (`FAIL`, `ok`) to recover a masked status** — Per-tool parsing of free text is brittle and the output is not in the timeline; `masked` is honest and tells the agent to rerun without the pipe.
- **Add the branch commits and numstat to the `git` source** — Changes the cached shape (a schema bump) and makes every prime render pay for a review-only field.

## Design

### Check command rules (session/query/verify.go)

`CheckCommand(cmd string) (label string, masked bool, ok bool)` splits a command into stages on `&&`, `||`, `;`, `|` and newlines (quotes respected), drops leading `cd <dir>` stages, environment assignments and the wrappers `mise x … --`, `mise exec … --`, `env`, `time`, `nice`, and keeps the stages that are checks. `label` is those stages joined with ` && `, whitespace collapsed, at most 120 runes. `masked` is true when a check stage's output is piped onward or the command ends in `|| true`, `; true` or `|| :`.

Checks: `go test|build|vet`, `gofmt -l`, `golangci-lint run`; `npm|pnpm|yarn|bun test` and `… run <script>` where the script name contains test, build, typecheck, lint or check; `npx|pnpx|bunx` running `vitest`, `jest`, `tsc`, `eslint`; bare `vitest`, `jest`, `tsc`, `eslint`; `pytest`, `python -m pytest`, `tox`, `ruff check`, `mypy`; `cargo test|build|check|clippy`; `make` with no target or a target among test, check, build, lint, all; `mvn test|verify|package`; `gradle`/`./gradlew` test, build, check; `rspec`, `bundle exec rspec|rake`.

`(s *Service) Verification(ctx, VerificationArgs{Dirs []string; Since time.Duration}) (Verification, error)` finds the account's sessions whose `cwd` or `project_path` is exactly one of `Dirs`, reads kinds `bash` and `edit` (limit 300) and kind `result` (limit 500) since `now-Since` straight from the store port (four round trips: find, two activity reads, rejected tool uses), pairs each check with its result by tool use id, and returns `Runs` (newest run of each label, newest first, at most 10) and `Edits` (edit activities newer than the oldest run kept, newest first, at most 200). Status: no result is `unknown`; else `masked` when masked; else `failed` when `is_error` or a non-zero `exit_code`; else `interrupted` when interrupted; else `passed`. A run whose leading `cd` leaves the top level (an absolute path outside `Dirs`' root, or `..` that climbs out) is skipped.

### verify source and template

`ctxdata.Verify{Meta; Runs []CheckRun; Days int}` with `CheckRun{Command, Status string; ExitCode int; HasExitCode bool; At time.Time; SessionID string; Stale bool; StaleReason string; EditsSince int; EditedSince []string}` (at most 5 base names). `collect/sources/sessionsource` gains `Checks(ctx, dirs []string, since time.Duration) ([]ctxdata.CheckRun, []ctxdata.Edit, error)`, behind a new optional `ctxsource.CheckSource` in `Deps.Checks` (nil: the source is disabled with `store disabled`). The source then marks staleness with `markStale` (collect/ctxsource/verify.go) from the edits, the mtimes of `gitprobe.Changed` paths, and `gitprobe.HeadMovesSince(ctx, t)` (`git reflog show --date=unix --format=%gd%x1f%gs -n 50 HEAD`: the reflog actions after `t`). StaleReason is `N files edited since` or `HEAD moved (checkout)`.

`builtin/verify.tmpl` (maxChars 1500, sources [verify]):

```
checks (last 7 days, this directory):
  passed  14:02  go test -race ./...  — stale: 3 files edited since (sources.go, verify.go, …)
  failed  13:55  go vet ./... (exit 1)
  masked  12:10  npm run typecheck — output piped, exit status not its own
```

No runs prints `checks: none in the last 7 days`; a disabled or unavailable source prints its sentinel.

### changes source (git)

`gitprobe` gains `MergeBase(ctx, a, b) (sha string, at time.Time, err error)` (`merge-base` added to `Allowed`, with `--fork-point` refused as it is not needed), `CommitsBetween(ctx, base, n) ([]ctxdata.Commit, bool, error)` (`log base..HEAD -n n+1`, the bool says more exist) and `NumStat(ctx, base) ([]ctxdata.FileChange, error)` (`diff --numstat -z -M base...HEAD`, renames as `OldPath` → `Path`, binary files `-` as `Binary`).

`ctxdata.Changes{Meta; BaseRef, MergeBase string; MergeBaseTime time.Time; Commits []Commit; MoreCommits bool; Files []FileChange; MoreFiles bool; Added, Removed int; Stories, Plans []DocSummary}`, caps 50 commits and 100 files (totals count every file). The base is the one the `git` source uses (`baseRef`). Story and plan files in the diff are looked up through an optional `ctxsource.DocLookup` (`Summaries(ctx, kind string, ids []string) ([]ctxdata.DocSummary, error)`, implemented by `docsource`); a deleted one has status `deleted`. Disabled with the BRANCH sentinel when not a repository, on a detached HEAD or with no base; HEAD equal to the base is fresh with no commits.

### touches source (captured sessions)

`(s *Service) BranchTouches(ctx, BranchTouchesArgs{GitOrigin string; Paths []string; Since time.Time}) ([]FileSession, error)` runs `FileHistory` scoped to the escaped, anchored git origin, with the path regex `(^|/)(?:p1|p2|…)$` over at most 100 paths (each `regexp.QuoteMeta`), and keeps sessions whose `LastTouch` is after `Since`, most recent first, at most 10. `ctxdata.Touches{Meta; Items []Touch}`, `Touch{SessionID string; FirstTouch, LastTouch time.Time; Files []string; LinesAdded, LinesRemoved int}`. `sessionsource.Touches(ctx, cwd string, paths []string, since time.Time)` resolves the origin like `Bundle`. The source computes the base, merge base and paths with the `changes` probe functions; `Deps.Touches` nil disables it.

### review-brief template

`builtin/review-brief.tmpl` (maxChars 4000, sources [git, changes, touches, verify, worktree, pr]):

```
branch: fix/context-report-accuracy → origin/main (merge base 7e0d214, 2026-12-18 14:58)
commits (11):
  ee4c976 ghprobe: a pull request from another owner's fork never fills pr
  …
files (24, +612 −148):
  collect/ghprobe/ghprobe.go  +88 −21
  …
stories: 0181-xxx Title [complete], …
plans: 0025-tb2 Implement context report accuracy fixes [complete]
sessions that edited these files:
  398e2f1b  14:55–17:40  18 files  +590 −140
checks:
  passed  17:31  go test -race ./...
uncommitted: 2 files
pr: #87 Context report accuracy …
```

Each block is skipped when its source is not fresh, with the footer naming unavailable sources as today.

### Error Handling

Every new source follows the existing contract: a source that cannot work here returns a Disabled value with a sentinel and no error; a failure is an error (store failures go through `storeSentinel`, git failures through `fallbackSentinel("BRANCH")`), and the template footer names unavailable sources. A run with no paired result is `unknown`, never `passed`. A failure to stat a changed file or read the reflog fails the `verify` source rather than reporting a run as current.

### Edge Cases

- Masked exit status: pipes, `|| true`, `; true`, `|| :`.
- `cd` out of the repository before the check.
- A check still running, or its result older than the window: `unknown`.
- Detached HEAD, no default branch, no base ref, HEAD equal to the base.
- Renamed and binary files in numstat; paths with spaces or non-ASCII (NUL-separated output).
- A branch with more than 50 commits or 100 files: totals stay exact, lists say more.
- Subagent tool calls are not in the timeline, so a check run only by a subagent is not seen; the docs say so.
- A session in another worktree of the same repository is not in `verify`'s scope but is in `touches`'.

## Considerations

- **Security:** Commands and file names come from captured data that was redacted at capture; the reports are data, not instructions, like every context template. `merge-base` joins the read-only allow list without options that write. `verify` and `changes` are never cached, so no new data reaches the context cache file; `touches` caches session ids, file names and counts in the existing 0600 file.
- **Performance:** `verify`: four store round trips, bounded by `StoreTimeout`, plus one stat per changed file and one reflog read. `changes`: three git calls. `touches`: the `FileHistory` scan of the newest 500 file events of the origin. None runs at SessionStart.

## Testing

Unit tests for `CheckCommand` (table of commands, masked cases, wrappers, `cd` cases) and `Verification` and `BranchTouches` against `memsession` with seeded activities and file events; gitprobe tests against temporary repositories (merge base, numstat with a rename, a binary file and a path with a space, reflog moves); ctxsource tests with fakes for disabled, unavailable and fresh values and for `markStale`; golden renders of both templates in `collect/ctxtmpl`; the existing loader test's built-in list updated. The MongoDB store runs the same query tests when `MIND_PALACE_TEST_MONGODB_URI` is set. Finally a real render of both templates on this repository.

## Scope

**In scope:**

- The `verify`, `changes` and `touches` sources and their `ctxdata` types
- The `verify` and `review-brief` built-in templates
- `docs/context-templates.md`, `PROTOCOL.md`, README, `skills/clued-context/SKILL.md` and the `render_context` tool description

**Out of scope:**

- Adding either template to the prime report — needs latency measured over a clued server first
- A repository setting for extra check commands — follows once the built-in list proves the shape
- Subagent transcripts in the activity timeline — a separate change to `session/query`
- A `budget`, `peers` or `impact` report — suggested alongside; not asked for

## Open Questions

- [ ] Should the Stop guard use `verify` to refuse a done claim made after a stale or failed check? Decide after the report has been used for a while. — robbiebyrd
