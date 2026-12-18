---
id: 0188-97k
title: Check runs and their results in session/query
purpose: Decide which Bash calls were build or test checks and whether each passed, from captured data, so the verify report has a source of truth.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-18T23:03:00.051Z"
updated: "2026-12-18T23:03:00.051Z"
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
      - mind-palace/session/query/verify.go
      - mind-palace/session/query/verify_test.go
  specs:
    - docs/plans/0026-mah-dsgn-verify-and-review-brief-context-reports.md
  plans:
    - ["0027-cmw", "included", ["1"]]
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

# Check runs and their results in session/query

## Problem Statement

Nothing in clued says whether a build or test command passed: `bash-outcome` only records whether stderr was written. The activity timeline holds each Bash call and its result line (`is_error`, `exit_code`, `interrupted`), but nothing pairs them or knows which commands are checks.

This story adds `CheckCommand` and `Service.Verification` in `session/query` (plan 0027-cmw section 1.1, design in 0026-mah: Check command rules).

**Impact:** Without it the verify report (0027-cmw 2.1) has no data, and agents keep claiming work is done on a stale or piped test run.

## Steps

### 1: CheckCommand table test

`TestCheckCommand` with the cases listed in 0027-cmw 1.1 Step 1: wrappers (`cd`, env assignments, `mise x … --`), masked pipes and `|| true`, quoted text that is not a command, non-check scripts, the 120-rune label cap.

### 2: Verification tests against memsession

Seeded sessions in `/r` and in a worktree, runs that fail by `is_error`, by exit code, that have no result, are piped, interrupted, older duplicates, a `cd` out of the tree, a rejected call, edits before and after; `TestVerificationRoundTrips` with a counting store (at most four calls).

### 3: Implement verify.go

Quote-aware stage splitting, the built-in check list from 0026-mah, pairing by tool use id, statuses `passed`, `failed`, `interrupted`, `masked`, `unknown`; newest run per label, at most 10 runs and 200 edits; store port calls only (FindSessions, Activities twice, RejectedToolUses).

### 4: Run in-memory and MongoDB suites, commit

`go test -race ./session/query/` without and with `MIND_PALACE_TEST_MONGODB_URI`; commit signed off.

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && go test -race ./session/query/ -run 'CheckCommand|Verification'
- [ ] A piped or `|| true` check is `masked`; a check with no result is `unknown`; neither is ever `passed`.
- [ ] Only sessions whose cwd or project path equals one of `Dirs` are read; a `cd` outside the tree skips the run.
- [ ] `Verification` makes at most four store calls.
- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./...

## Work Log
