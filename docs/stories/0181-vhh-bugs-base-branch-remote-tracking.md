---
id: 0181-vhh
title: LOG and DIFF-STAT read the remote-tracking default branch
purpose: The prime report's base log and diff must reflect what the branch would merge into, not a stale local main.
type: bugs
status: complete
priority: "2"
effort: S
created: "2026-12-18T15:05:48.589Z"
updated: "2026-12-18T15:41:03.059Z"
started: "2026-12-18T15:06:45.339Z"
completed: "2026-12-18T15:41:03.059Z"
tags:
  - context
  - prime
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  specs:
    - docs/plans/0024-g0c-dsgn-context-report-accuracy.md
  plans:
    - ["0025-tb2", "included", ["1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# LOG and DIFF-STAT read the remote-tracking default branch

## Problem Statement

The git source finds the default branch through `origin/HEAD` but reads `refs/heads/<default>` for `BaseLog` and `DiffStat`. A local `main` 9 commits behind `origin/main` made a merged branch show 397 files, +44,116 lines of diff.

**Issue:** mind-palace/collect/ctxsource/sources.go:236-251

## Steps

### 1: Failing tests

`TestHasRef`, `TestBaseIsTheRemoteTrackingBranch`, `TestBaseFallsBackToTheLocalBranch`, `TestDefaultBranchOnlyOnTheRemoteHasALog` (renamed), the remote-ref timeout case, and a prime test for `LOG:origin/main` / `no diff against origin/main` (plan 0025-tb2, 1.1).

### 2: Implement

`gitprobe.Probe.HasRef`; base = `refs/remotes/origin/<default>` else `refs/heads/<default>`; `ctxdata.Git.BaseRef`; templates 050 and 070; `ctxcache.Schema = 2`; regenerate `full.golden`.

### 3: Verify and commit

`go test -race ./collect/...`, gofmt, vet; signed-off commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./collect/gitprobe/ ./collect/ctxsource/ ./collect/prime/ ./collect/ctxcache/`
- [x] A repository whose local `main` is behind `origin/main` renders `=== LOG:origin/main ===` from origin's newest commit, and a merged branch shows `no diff against origin/main`.
- [x] A repository without `origin` renders `LOG:main` and its diff as before.

## Files

- `mind-palace/collect/gitprobe/gitprobe.go`
- `mind-palace/collect/ctxsource/sources.go`
- `mind-palace/collect/ctxdata/ctxdata.go`
- `mind-palace/collect/ctxcache/ctxcache.go`
- `mind-palace/collect/ctxtmpl/builtin/prime/050-log-base.tmpl`
- `mind-palace/collect/ctxtmpl/builtin/prime/070-diff-stat.tmpl`
- `mind-palace/collect/prime/testdata/full.golden`

## Work Log

### 2026-12-18T15:40:57.237Z - Implemented by a parallel agent in worktree ctx/0181-base-ref (f47cb40), cherry-picked as 1c7680c. Rendered on this repository with local main at 7e0d214 behind origin/main: LOG:origin/main starts at bfd7305; fix/security-alerts (merged #83) shows "no diff against origin/main".
