---
id: 0191-204
title: 'touches source: the captured sessions that edited the branch'
purpose: Say which captured sessions, worktrees included, wrote the files a branch changes, with their line counts.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-18T23:03:25.339Z"
updated: "2026-12-18T23:32:02.722Z"
started: "2026-12-18T23:19:10.135Z"
completed: "2026-12-18T23:32:02.722Z"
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
    files:
      - mind-palace/session/query/touches.go
      - mind-palace/collect/ctxdata/ctxdata.go
      - mind-palace/collect/sources/sessionsource/sessionsource.go
      - mind-palace/collect/ctxsource/source.go
      - mind-palace/collect/ctxsource/changes.go
      - mind-palace/collect/ctxsource/sources.go
      - mind-palace/collect/prime/prime.go
      - mind-palace/cli/context.go
      - mind-palace/session/sessionmcp/sessionmcp.go
      - docs/context-templates.md
  specs:
    - docs/plans/0026-mah-dsgn-verify-and-review-brief-context-reports.md
  stories:
    - ["0189-smx", "depends"]
  plans:
    - ["0027-cmw", "included", ["4"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# touches source: the captured sessions that edited the branch

## Problem Statement

`file_history` answers one path regex at a time, and a session's `git_branch` is only the branch it started on, so no report can say which sessions produced a branch.

This story adds `query.BranchTouches` and the `touches` source over the branch's changed paths from the `changes` probe functions (0189-smx), matched across every session of the git origin after the merge base (plan 0027-cmw section 4.1, design 0026-mah: touches source).

**Impact:** review-brief cannot credit the sessions, including parallel agents in worktrees, that wrote the branch.

## Steps

### 1: Failing tests

memsession file events: a worktree session's absolute path matches the relative path, a session before `Since` and another origin are dropped, regex metacharacters in paths are escaped, 150 paths are capped at 100; `TestTouchesSource` disabled, unavailable and fresh.

### 2: BranchTouches

`FileHistory` scoped to `^` + quoted origin + `$` with `(^|/)(?:…)$` over at most 100 quoted paths; keep `LastTouch` after `Since`, newest first, at most 10.

### 3: Data, adapter and source

`ctxdata.Touches`, `ctxdata.Touch`; `sessionsource.Touches` (origin as in `Bundle`); `TouchSource`, `Deps.Touches`; `touchesSource` (MaxAge 30 s, git fingerprint plus session stamp, store timeout, `storeSentinel("TOUCHES")`), paths from `branchBase` and `NumStat`; wire beside `Checks`.

### 4: Docs, checks, commit

`.Touches` rows and freshness row; tests in memory and with MongoDB; commit signed off.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go test -race ./session/query/ ./collect/... -run Touches
- [x] A session that edited the same repository-relative path in another worktree is listed; one that last touched it before the merge base is not.
- [x] Paths with regex metacharacters match literally, and more than 100 paths do not fail the query.
- [x] Without `Deps.Touches` the source is disabled; a store failure makes it unavailable and the footer names it.
- [x] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./...

## Work Log

### 2026-12-18T23:31:54.906Z - Implemented in eb250c3 and merged into feat/verify-review-brief at a11507c: query.BranchTouches (anchored origin, (^|/)(?:paths)$ over at most 100 quoted paths, FileHistory limit 10, LastTouch after the merge base), ctxdata.Touches and Touch (Files mapped back to repository-relative branch paths), ctxsource.TouchSource and Deps.Touches, touchesSource in touches.go (MaxAge 30 s, git fingerprint plus session stamp, store timeout, storeSentinel TOUCHES; fresh and empty with no base), sessionsource.Touches, wiring in prime, cli and sessionmcp, rootTypes. Beyond the plan: ctxcache drops cached touches when sessions or memory are forgotten (PROTOCOL.md and docs updated), and session/mongosession/touches_test.go runs the regexes against MongoDB. A git failure shows the store sentinel (cause in Meta.Error). gofmt, vet, go test -race on query, collect, cli and sessionmcp pass on the merged branch; the MongoDB touches test passes on 127.0.0.1:27031.
