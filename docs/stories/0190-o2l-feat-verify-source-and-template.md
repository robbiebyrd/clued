---
id: 0190-o2l
title: 'verify report: each check''s last run and whether code changed since'
purpose: Let an agent or person see in one render whether the build and tests passed against the code as it is now.
type: feat
status: pending
priority: "3"
effort: L
created: "2026-12-18T23:03:24.185Z"
updated: "2026-12-18T23:03:24.185Z"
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
      - mind-palace/collect/ctxsource/verify.go
      - mind-palace/collect/ctxtmpl/builtin/verify.tmpl
      - mind-palace/collect/ctxdata/ctxdata.go
      - mind-palace/collect/gitprobe/gitprobe.go
      - mind-palace/collect/sources/sessionsource/sessionsource.go
      - mind-palace/collect/ctxsource/source.go
      - mind-palace/collect/ctxsource/sources.go
      - mind-palace/collect/prime/prime.go
      - mind-palace/cli/context.go
      - mind-palace/session/sessionmcp/sessionmcp.go
      - docs/context-templates.md
  specs:
    - docs/plans/0026-mah-dsgn-verify-and-review-brief-context-reports.md
  stories:
    - ["0188-97k", "depends"]
  plans:
    - ["0027-cmw", "included", ["2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# verify report: each check's last run and whether code changed since

## Problem Statement

With check runs available from `query.Verification` (0188-97k), the context system still has no source or template for them, and nothing judges whether a passing run still holds after edits, hand changes or a checkout.

This story adds the `verify` source, staleness marking and the `verify` built-in template (plan 0027-cmw section 2.1, design 0026-mah: verify source and template).

**Impact:** Resumed sessions and done claims rely on memory of a test run that may predate the last edit.

## Steps

### 1: Failing tests

`TestMarkStale` (edit after, newer mtime, reflog checkout after, reflog commit after not stale), `TestHeadMovesSince` in a temp repository, `TestVerifySourceDisabledWithoutChecks`, `TestVerifySourceUnavailableOnStoreError`, golden renders of `verify` with runs and with none, the loader's built-in list.

### 2: Data, probe and adapter

`ctxdata.Verify`, `ctxdata.CheckRun`, `ctxdata.Edit`; `gitprobe.HeadMovesSince` over `reflog show --date=unix`; `sessionsource.Checks`; `ctxsource.CheckSource` and `Deps.Checks`.

### 3: Source and staleness

`verifySource` (`Rule{Always: true}`, store timeout, `storeSentinel("VERIFY")`), dirs = render directory and git top level, 7 days; `markStale` from edits, mtimes of changed files and non-commit HEAD moves; wire `Checks` in prime, `cli/context.go` and sessionmcp.

### 4: Template and docs

`builtin/verify.tmpl` as laid out in 0026-mah; `docs/context-templates.md` rows, "Never cached" and the note that subagent and other-worktree runs are not counted.

### 5: Checks and commit

gofmt, vet, `go test -race ./collect/... ./cli/ ./session/sessionmcp/`; render on this repository; commit signed off.

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && go test -race ./collect/... ./cli/ ./session/sessionmcp/
- [ ] A passing run is marked stale after a captured edit, a newer mtime on a changed file, or a checkout, pull, reset, rebase or merge; a commit alone does not make it stale.
- [ ] Without `Deps.Checks` the source is disabled (`store disabled`); a store failure makes it unavailable and the footer names it.
- [ ] `context render verify` on this repository lists the checks this session ran with the right status.
- [ ] The prime report is unchanged and `ctxcache.Schema` is still 2.
- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./...

## Work Log
