---
id: 0186-f7n
title: pr shows the branch's merged or closed pull request when none is open
purpose: A merged branch should say so instead of reporting no pull request.
type: impr
status: complete
priority: "3"
effort: S
created: "2026-12-18T15:05:52.938Z"
updated: "2026-12-18T15:41:04.216Z"
started: "2026-12-18T15:06:47.516Z"
completed: "2026-12-18T15:41:04.216Z"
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
    - ["0025-tb2", "included", ["5"]]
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

# pr shows the branch's merged or closed pull request when none is open

## Problem Statement

`ghprobe.OpenPR` lists `--state open` only, so `fix/security-alerts`, merged as #83, renders `pr: none` in prime and git-brief.

**Issue:** mind-palace/collect/ghprobe/ghprobe.go:211

## Steps

### 1: Failing tests

Fake-runner tests for open + merged, merged + closed, none, not set up; render tests for `pr: none (#83 merged: …)` in BRANCH and git-brief (plan 0025-tb2, 5.1).

### 2: Implement

`BranchPR` replaces `OpenPR` with `--state all --limit 5`; open one in `Number`…, else highest-numbered in `ClosedNumber`, `ClosedTitle`, `ClosedState`; templates 040 and git-brief.

### 3: Verify and commit

`go test -race ./collect/...`, gofmt, vet; signed-off commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./collect/ghprobe/ ./collect/ctxsource/ ./collect/prime/`
- [x] A merged branch renders `pr: none (#<n> merged: <title>)`; an open pull request renders as before and `.PR.Number` still means the open one.

## Files

- `mind-palace/collect/ghprobe/ghprobe.go`
- `mind-palace/collect/ctxdata/ctxdata.go`
- `mind-palace/collect/ctxsource/sources.go`
- `mind-palace/collect/ctxtmpl/builtin/prime/040-branch.tmpl`
- `mind-palace/collect/ctxtmpl/builtin/git-brief.tmpl`

## Work Log

### 2026-12-18T15:40:57.392Z - Implemented by a parallel agent in worktree ctx/0186-closed-pr (8e92759), cherry-picked as 50bf688. Security review: a fork's branch of the same name could put an attacker's PR title into the report; 8e96699 skips closed fork PRs and cuts titles to one line of 120 runes, ee4c976 extends the rule to open PRs and keeps a fork PR only when the origin remote's owner holds it. Rendered on fix/security-alerts: "pr: none (#83 merged: Security alerts: …)".
