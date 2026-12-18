---
id: 0191-204
title: 'touches source: the captured sessions that edited the branch'
purpose: Say which captured sessions, worktrees included, wrote the files a branch changes, with their line counts.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-18T23:03:25.339Z"
updated: "2026-12-18T23:03:25.339Z"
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
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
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

- [ ] VERIFY: cd mind-palace && go test -race ./session/query/ ./collect/... -run Touches
- [ ] A session that edited the same repository-relative path in another worktree is listed; one that last touched it before the merge base is not.
- [ ] Paths with regex metacharacters match literally, and more than 100 paths do not fail the query.
- [ ] Without `Deps.Touches` the source is disabled; a store failure makes it unavailable and the footer names it.
- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./...

## Work Log
