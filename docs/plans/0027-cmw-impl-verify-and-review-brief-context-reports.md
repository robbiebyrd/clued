---
id: 0027-cmw
title: Implement the verify and review-brief context reports
type: impl
status: complete
priority: "3"
created: "2026-12-18T23:02:16.911Z"
updated: "2026-12-19T00:03:04.806Z"
completed: "2026-12-19T00:03:04.806Z"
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
  specs:
    - docs/plans/0026-mah-dsgn-verify-and-review-brief-context-reports.md
  plans:
    - ["0026-mah", "parent"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Implement the verify and review-brief context reports

## Summary

**Goal:** `context render verify` and `context render review-brief` (and `render_context`) print the reports designed in 0026-mah.

**Problem:** No context report says whether the checks passed against the current code or what a branch holds and who wrote it.

**Approach:** Five phases: the check rules in `session/query`, the `verify` source and template, the git `changes` source, the `touches` source, then the `review-brief` template and the documentation. Phases 1 and 3 can run in parallel, then 2 and 4, then 5.

---

# Part 2 — Implementation

**Architecture:** Rules live where CLAUDE.md puts them: what counts as a check and how a run is paired and judged in `session/query`; git reads in `collect/gitprobe` (read-only, through `Allowed`); `collect/sources/sessionsource` and `docsource` translate into `ctxdata`; `collect/ctxsource` registers the sources and marks staleness; templates only format.

**Tech Stack:** Go 1.26, `text/template` context templates, the `session.Store` port (memsession, mongosession), git CLI through `gitprobe`.

## Constraints

- `ctxcache.Schema` stays 2; no existing `ctxdata` type changes shape.
- No new `session.Store` port method; `Verification` calls existing port methods (FindSessions, Activities, RejectedToolUses) directly, at most four round trips.
- `gitprobe.Allowed` gains `merge-base` only; `--fork-point` is refused; every new git call passes refs after `--end-of-options`.
- `verify` and `changes` use `Rule{Always: true}`; `touches` uses MaxAge 30 s with `fingerprint.Git` and `ctxcache.StampSum(ConfigDir, "session")`; none is `Warm`; neither template is used by `prime`.
- New optional deps are separate interfaces (`CheckSource`, `TouchSource`, `DocLookup`) so existing fakes of `SessionSource` and `DocSource` keep compiling; nil disables the source with `collect.StoreDisabled` (store) or the BRANCH fallback (git).
- Windows: mtimes and reflog work the same; nothing uses the daemon socket.
- `gofmt -l .` empty, `go vet ./...` silent, `go test -race ./...` green, and with `MIND_PALACE_TEST_MONGODB_URI` set.
- Commits signed off (`git commit -s`, `Signed-off-by: Robbie Byrd <me@robbiebyrd.com>` plus the Co-Authored-By trailer).

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/session/query/verify.go` | create | `CheckCommand`, `Verification`, `CheckRun`, `EditEvent` |
| `mind-palace/session/query/touches.go` | create | `BranchTouches` over `FileHistory` |
| `mind-palace/collect/ctxdata/ctxdata.go` | modify | `Verify`, `CheckRun`, `Edit`, `Changes`, `FileChange`, `Touches`, `Touch` |
| `mind-palace/collect/gitprobe/gitprobe.go` | modify | `MergeBase`, `CommitsBetween`, `NumStat`, `HeadMovesSince`; `merge-base` in `Allowed` |
| `mind-palace/collect/sources/sessionsource/sessionsource.go` | modify | `Checks`, `Touches` |
| `mind-palace/collect/sources/docsource/docsource.go` | modify | `Summaries` |
| `mind-palace/collect/ctxsource/source.go` | modify | `CheckSource`, `TouchSource`, `DocLookup`; `Deps.Checks`, `Deps.Touches` |
| `mind-palace/collect/ctxsource/verify.go` | create | `verifySource`, `markStale` |
| `mind-palace/collect/ctxsource/changes.go` | create | `changesSource`, `touchesSource`, `branchPaths` |
| `mind-palace/collect/ctxsource/sources.go` | modify | register the three sources in `New` |
| `mind-palace/collect/prime/prime.go` | modify | pass `Checks` and `Touches` deps through |
| `mind-palace/cli/context.go` | modify | wire the session source as `Checks` and `Touches` |
| `mind-palace/session/sessionmcp/sessionmcp.go` | modify | wire the same; `render_context` description names the new built-ins |
| `mind-palace/collect/ctxtmpl/builtin/verify.tmpl` | create | the verify report |
| `mind-palace/collect/ctxtmpl/builtin/review-brief.tmpl` | create | the review-brief report |
| `docs/context-templates.md` | modify | fields, freshness rows, built-in templates |
| `PROTOCOL.md` | modify | built-in template list |
| `README.md` | modify | built-in template list |
| `skills/clued-context/SKILL.md` | modify | when to render verify and review-brief |

## Phase 1: Check command rules

### 1.1: CheckCommand and Verification in session/query

**Files:**
- Create: `mind-palace/session/query/verify.go`
- Test: `mind-palace/session/query/verify_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `func CheckCommand(cmd string) (label string, masked bool, ok bool)`; `type VerificationArgs struct{ Dirs []string; Since time.Duration }`; `type CheckRun struct{ Command, Status string; ExitCode *int; At time.Time; SessionID, ToolUseID, Cd string }` (Status one of `passed`, `failed`, `interrupted`, `masked`, `unknown`); `type EditEvent struct{ File string; At time.Time; SessionID string }`; `type Verification struct{ Runs []CheckRun; Edits []EditEvent }`; `func (s *Service) Verification(ctx context.Context, args VerificationArgs) (Verification, error)`.

- [ ] **Step 1: Write the CheckCommand table test** — `TestCheckCommand` cases, each `(cmd, label, masked, ok)`: `go test -race ./...` → `go test -race ./...`, false, true; `cd mind-palace && go vet ./... && go test ./...` → `go vet ./... && go test ./...`; `go test ./... | tail -5` → masked; `npm test || true` → masked; `mise x go@1.26.10 -- go build ./...` → `go build ./...`; `CGO_ENABLED=0 go build .` → `go build .`; `npm run typecheck` ok; `npm run dev` not ok; `git status` not ok; `make` ok; `make deploy` not ok; `echo 'go test'` not ok (quoted); `./gradlew check` ok; `python -m pytest -q` ok; a 300-character command → label of at most 120 runes.
- [ ] **Step 2: Write the Verification tests against memsession** — Seed two sessions with cwd `/r` and one with cwd `/r/.claude/worktrees/x`; activity lines: a check with an `is_error` result (`failed`), one with `exit_code` 2 and no `is_error` (`failed`, ExitCode 2), one with no result (`unknown`), one piped (`masked`), one interrupted, an older passing run of the same label (dropped: newest per label), a `cd /elsewhere && go test ./...` (skipped), a rejected call (dropped), and edits before and after the runs. `TestVerificationScopesToDirs`, `TestVerificationStatuses`, `TestVerificationNewestPerLabel`, `TestVerificationEditsAfterOldestRun`, `TestVerificationRoundTrips` (a counting store wrapper sees at most four calls).
- [ ] **Step 3: Run them to see them fail** — `cd mind-palace && go test ./session/query/ -run 'CheckCommand|Verification'`
- [ ] **Step 4: Implement verify.go** — Stage splitting respects single and double quotes and backslashes. Scope: `Store.FindSessions` with `ProjectPathRe`/cwd exact matches (`^` + `regexp.QuoteMeta(dir)` + `$`) for each dir, then `Store.Activities` twice (kinds `bash`,`edit` limit 300; kind `result` limit 500, both `Since: now-args.Since`), `Store.RejectedToolUses` once; pair by `ToolUseID`. A leading `cd` target is resolved against the session's cwd; outside the first dir's tree the run is skipped. Runs capped at 10, edits at 200.
- [ ] **Step 5: Run the package tests, then with MongoDB** — `cd mind-palace && go test -race ./session/query/ && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/query/`
- [ ] **Step 6: Commit** — `git commit -s -m 'query: check runs and their results for the verify report'`

**Validation:** `cd mind-palace && go test -race ./session/query/`

## Phase 2: verify source and template

### 2.1: Verify data, staleness and the built-in template

**Files:**
- Create: `mind-palace/collect/ctxsource/verify.go`
- Create: `mind-palace/collect/ctxtmpl/builtin/verify.tmpl`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/gitprobe/gitprobe.go`
- Modify: `mind-palace/collect/sources/sessionsource/sessionsource.go`
- Modify: `mind-palace/collect/ctxsource/source.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/prime/prime.go`
- Modify: `mind-palace/cli/context.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Modify: `docs/context-templates.md`
- Test: `mind-palace/collect/ctxsource/verify_test.go`
- Test: `mind-palace/collect/gitprobe/gitprobe_test.go`
- Test: `mind-palace/collect/sources/sessionsource/sessionsource_test.go`
- Test: `mind-palace/collect/ctxtmpl/render_test.go`
- Test: `mind-palace/collect/ctxtmpl/load_test.go`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `query.Verification`, `query.CheckRun`, `query.EditEvent` (1.1).
- Produces: `ctxdata.Verify{Meta; Runs []CheckRun; Days int}`; `ctxdata.CheckRun{Command, Status string; ExitCode int; HasExitCode bool; At time.Time; SessionID string; Stale bool; StaleReason string; EditsSince int; EditedSince []string}`; `ctxdata.Edit{File string; At time.Time}`; `type CheckSource interface{ Checks(ctx context.Context, dirs []string, since time.Duration) ([]ctxdata.CheckRun, []ctxdata.Edit, error) }`; `Deps.Checks CheckSource`; `type HeadMove struct{ At time.Time; Action string }` and `func (p Probe) HeadMovesSince(ctx context.Context, t time.Time) ([]HeadMove, error)` in gitprobe; root field `.Verify`; template `verify`.

- [ ] **Step 1: Write the failing tests** — `TestMarkStale`: a run before an edit → stale, `1 file edited since`, EditedSince base names deduplicated and capped at 5; a run before a changed file's mtime → stale; a reflog `checkout` after the run → `HEAD moved (checkout)`; a reflog `commit` after it → not stale; a `failed` run is never marked stale-only (stays failed, Stale set). `TestHeadMovesSince` in a temp repo (commit, checkout -b, commit; moves after t). `TestVerifySourceDisabledWithoutChecks`, `TestVerifySourceUnavailableOnStoreError`. Golden render of `verify` with fixed data and with no runs; `load_test` built-in list becomes `git-brief,prime,review-brief,team,verify,work` once phase 5 lands (here: `…,verify,work`).
- [ ] **Step 2: Run them to see them fail** — `cd mind-palace && go test ./collect/... -run 'MarkStale|HeadMoves|VerifySource|Render|Load'`
- [ ] **Step 3: Implement** — `HeadMovesSince` runs `reflog show --date=unix --format=%gd%x1f%gs -n 50 HEAD` and parses `HEAD@{<unix>}` and the action word before `:` in the subject. `verifySource`: Name `verify`, Field `Verify`, `Rule{Always: true}`, Timeout `d.storeTimeout()`; dirs are `d.Root` and the git top level when different; `since` 7 days; stale marking via `markStale(runs, edits, mtimes map[string]time.Time, moves []gitprobe.HeadMove)`, mtimes from `d.Git.Changed` joined to the top level and `os.Lstat` (a missing file is a deletion: its time is now). Sentinel `storeSentinel("VERIFY")`. Wire `Checks` in `prime.Collector`, `cli/context.go` and `sessionmcp` wherever `Sessions` is set from `sessionsource.New`. Template as in 0026-mah; times with the existing time formatting functions.
- [ ] **Step 4: Document the field and freshness** — `docs/context-templates.md`: a `.Verify` row in the source table, a `.Verify.Runs` row in the list entries, `.Verify` under "Never cached", the `verify` template in "The built-in templates", and the note that subagent runs and runs in other worktrees are not counted.
- [ ] **Step 5: Run the tests** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./collect/... ./cli/ ./session/sessionmcp/`
- [ ] **Step 6: Commit** — `git commit -s -m 'context: verify report: each check's last run and whether code changed since'`

**Validation:** `cd mind-palace && go run ./cmd/mind-palace context render verify`

## Phase 3: changes source

### 3.1: Branch commits, numstat and touched documents

**Files:**
- Create: `mind-palace/collect/ctxsource/changes.go`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/gitprobe/gitprobe.go`
- Modify: `mind-palace/collect/sources/docsource/docsource.go`
- Modify: `mind-palace/collect/ctxsource/source.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `docs/context-templates.md`
- Test: `mind-palace/collect/gitprobe/gitprobe_test.go`
- Test: `mind-palace/collect/ctxsource/changes_test.go`
- Test: `mind-palace/collect/sources/docsource/docsource_test.go`

**Depends on:** none

**Interfaces:**
- Produces: `func (p Probe) MergeBase(ctx context.Context, a, b string) (string, time.Time, error)`; `func (p Probe) CommitsBetween(ctx context.Context, base string, n int) ([]ctxdata.Commit, bool, error)`; `func (p Probe) NumStat(ctx context.Context, base string) ([]ctxdata.FileChange, error)`; `ctxdata.FileChange{Path, OldPath string; Added, Removed int; Binary bool}`; `ctxdata.Changes{Meta; BaseRef, MergeBase string; MergeBaseTime time.Time; Commits []Commit; MoreCommits bool; Files []FileChange; MoreFiles bool; Added, Removed int; Stories, Plans []DocSummary}`; `type DocLookup interface{ Summaries(ctx context.Context, kind string, ids []string) ([]ctxdata.DocSummary, error) }`; `func branchBase(ctx context.Context, git *gitprobe.Probe) (ref, short, mergeBase string, at time.Time, ok bool, err error)` in changes.go for 4.1; root field `.Changes`.

- [ ] **Step 1: Write the failing tests** — Temp repository with main, a branch with three commits that modify a file, rename one (`git mv a.go b.go`), add a binary file and a file named `has space.md`: `TestMergeBase`, `TestCommitsBetween` (n=2 → 2 and more=true), `TestNumStat` (rename OldPath/Path, Binary true with zero counts, the spaced path intact). `TestAllowedMergeBase` (allowed; `--fork-point` refused). `TestChangesSource`: detached HEAD and no base → disabled with the BRANCH fallback; HEAD equal to base → fresh with no commits; story file `docs/stories/0001-abc-feat-x.md` in the diff → `Stories` from a fake `DocLookup`, a deleted one → status `deleted`; 120 changed files → 100 listed, MoreFiles, totals over all 120. `TestSummaries` in docsource.
- [ ] **Step 2: Run them to see them fail** — `cd mind-palace && go test ./collect/gitprobe/ ./collect/ctxsource/ ./collect/sources/docsource/`
- [ ] **Step 3: Implement** — Numstat with `-z`: a rename record is `added\tremoved\t\0old\0new\0`. The base comes from the same `baseRef` the git source uses. Document ids are parsed from file names in the configured plan and story directories (`AAAA-BBB-` prefix). `changesSource`: Name `changes`, Field `Changes`, `Rule{Always: true}`, Sentinel `fallbackSentinel("BRANCH")`.
- [ ] **Step 4: Document the field** — `.Changes` and `.Changes.Files` rows, `.Changes` under "Never cached".
- [ ] **Step 5: Run the tests** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./collect/...`
- [ ] **Step 6: Commit** — `git commit -s -m 'context: changes source: the branch's commits and files against its base'`

**Validation:** `cd mind-palace && go test -race ./collect/...`

## Phase 4: touches source

### 4.1: Sessions that edited the branch's files

**Files:**
- Create: `mind-palace/session/query/touches.go`
- Modify: `mind-palace/collect/ctxdata/ctxdata.go`
- Modify: `mind-palace/collect/sources/sessionsource/sessionsource.go`
- Modify: `mind-palace/collect/ctxsource/source.go`
- Modify: `mind-palace/collect/ctxsource/changes.go`
- Modify: `mind-palace/collect/ctxsource/sources.go`
- Modify: `mind-palace/collect/prime/prime.go`
- Modify: `mind-palace/cli/context.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Modify: `docs/context-templates.md`
- Test: `mind-palace/session/query/touches_test.go`
- Test: `mind-palace/collect/ctxsource/changes_test.go`
- Test: `mind-palace/collect/sources/sessionsource/sessionsource_test.go`

**Depends on:** 3.1

**Interfaces:**
- Consumes: `branchBase`, `Probe.NumStat` (3.1); `query.FileHistory`.
- Produces: `type BranchTouchesArgs struct{ GitOrigin string; Paths []string; Since time.Time }`; `func (s *Service) BranchTouches(ctx context.Context, args BranchTouchesArgs) ([]FileSession, error)`; `ctxdata.Touches{Meta; Items []Touch}`; `ctxdata.Touch{SessionID string; FirstTouch, LastTouch time.Time; Files []string; LinesAdded, LinesRemoved int}`; `type TouchSource interface{ Touches(ctx context.Context, cwd string, paths []string, since time.Time) ([]ctxdata.Touch, error) }`; `Deps.Touches TouchSource`; root field `.Touches`.

- [ ] **Step 1: Write the failing tests** — memsession with file events from three sessions of one origin (one in a worktree path `/w/x/collect/a.go`, one before `Since`, one on an unrelated file) and one of another origin: `TestBranchTouchesMatchesRelativePaths` (worktree session included), `TestBranchTouchesSince`, `TestBranchTouchesOtherOrigin`, `TestBranchTouchesRegexEscapes` (a path `a+b(1).go`), `TestBranchTouchesCapsPaths` (150 paths → regex over 100, no error). `TestTouchesSource` disabled without `Deps.Touches`, unavailable on a store error, fresh with items.
- [ ] **Step 2: Run them to see them fail** — `cd mind-palace && go test ./session/query/ ./collect/ctxsource/ -run Touches`
- [ ] **Step 3: Implement** — Origin regex `^` + `regexp.QuoteMeta(origin)` + `$`; path regex `(^|/)(?:` + quoted paths joined by `|` + `)$`; keep `LastTouch.After(Since)`, newest first, at most 10. `touchesSource`: Name `touches`, Field `Touches`, MaxAge 30 s, fingerprint `fingerprint.Join(git fingerprint, d.ServerURL, d.account(), ctxcache.StampSum(d.ConfigDir, "session"))`, Timeout `d.storeTimeout()`, Sentinel `storeSentinel("TOUCHES")`; no base or no changed files → fresh and empty. Wire `Touches` beside `Checks`.
- [ ] **Step 4: Document the field and freshness** — `.Touches` row and freshness row ("no session deleted on this machine, HEAD and refs unchanged, at most 30 seconds").
- [ ] **Step 5: Run the tests, then with MongoDB** — `cd mind-palace && go test -race ./session/query/ ./collect/... && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/query/`
- [ ] **Step 6: Commit** — `git commit -s -m 'context: touches source: the captured sessions that edited the branch'`

**Validation:** `cd mind-palace && go test -race ./session/query/ ./collect/...`

## Phase 5: review-brief template and documentation

### 5.1: review-brief, docs and the real render

**Files:**
- Create: `mind-palace/collect/ctxtmpl/builtin/review-brief.tmpl`
- Modify: `mind-palace/collect/ctxtmpl/load_test.go`
- Modify: `mind-palace/collect/ctxtmpl/render_test.go`
- Modify: `mind-palace/session/sessionmcp/sessionmcp.go`
- Modify: `docs/context-templates.md`
- Modify: `PROTOCOL.md`
- Modify: `README.md`
- Modify: `skills/clued-context/SKILL.md`

**Depends on:** 2.1, 3.1, 4.1

**Interfaces:**
- Consumes: `.Git`, `.Changes`, `.Touches`, `.Verify`, `.Worktree`, `.PR`.

- [ ] **Step 1: Write the failing golden tests** — Render `review-brief` with fixed data: all fresh (the layout in 0026-mah); `.Touches` unavailable (block skipped, footer names it); `.Changes` disabled on a detached HEAD (only the branch line with the fallback); 60 commits and 120 files (lists cut, `…` and the exact totals). Loader list `git-brief,prime,review-brief,team,verify,work`.
- [ ] **Step 2: Run them to see them fail** — `cd mind-palace && go test ./collect/ctxtmpl/`
- [ ] **Step 3: Write review-brief.tmpl** — maxChars 4000, sources `[git, changes, touches, verify, worktree, pr]`; at most 20 commits and 30 files printed, each block guarded by its `.State`.
- [ ] **Step 4: Update the documentation** — `docs/context-templates.md` built-in section with both templates' text; PROTOCOL.md and README lists of built-ins; `render_context` description in sessionmcp.go; `skills/clued-context/SKILL.md`: render `verify` before claiming a change works or when resuming, `review-brief` before writing a pull request description.
- [ ] **Step 5: Full checks** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./... && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./...`
- [ ] **Step 6: Render both on this repository** — On a branch with commits against origin/main, after running `go test` in this session, check every line against `git log`, `git diff --numstat` and `find_sessions` / `get_activities`; then edit a file and render `verify` again to see it go stale. — `cd mind-palace && go run ./cmd/mind-palace context render verify && go run ./cmd/mind-palace context render review-brief`
- [ ] **Step 7: Commit** — `git commit -s -m 'context: review-brief template; docs for verify and review-brief'`

**Validation:** `cd mind-palace && go test -race ./...`

## Acceptance Criteria

- [ ] `context render verify` lists the newest run of each check run in this directory's sessions in the last 7 days with passed, failed, interrupted, masked or unknown, and marks a run stale after a captured edit, a changed file's newer mtime or a non-commit HEAD move.
- [ ] A piped or `|| true` check is `masked`, never `passed`; a check with no captured result is `unknown`.
- [ ] `context render review-brief` shows the base and merge base, the branch's commits, files with line counts, touched stories and plans, the sessions that edited those files since the merge base (worktree sessions included), the checks, uncommitted files and the pull request.
- [ ] Each new source is disabled or unavailable on its own with the footer naming it, and the other blocks still print.
- [ ] `ctxcache.Schema` is still 2; the prime report and its timings are unchanged.
- [ ] gofmt, vet, build and `go test -race ./...` pass, with and without `MIND_PALACE_TEST_MONGODB_URI`.
- [ ] `docs/context-templates.md`, PROTOCOL.md, README, the `render_context` description and `skills/clued-context/SKILL.md` name both templates and the three sources.

## Self-Review

| Requirement | Delivered by |
|---|---|
| Check rules and status from tool results | 1.1 |
| Masked exit status | 1.1, Step 1 |
| Staleness from edits, mtimes and reflog | 2.1, Steps 1 and 3 |
| verify template | 2.1 |
| Branch commits and numstat with renames, binaries, spaces | 3.1 |
| Touched stories and plans | 3.1 |
| Sessions that edited the branch, worktrees included | 4.1 |
| review-brief template and docs | 5.1 |
| Not in prime, Schema unchanged | Constraints; 5.1 full checks |

**Placeholder scan:** No TBDs; every type, function and rule named in a later section is produced by an earlier one's Interfaces.
**Residual risk:** Checks run only inside subagents are not seen (documented). The built-in check list will miss repository-specific scripts until a configuration key exists.

## Next Steps

1. Measure `verify` latency over clued.cloud and decide whether a one-line VERIFY section belongs in the prime report.
2. A `context.verify.commands` repository key for extra checks.
3. Decide whether the Stop guard should read `verify` (open question in 0026-mah).
