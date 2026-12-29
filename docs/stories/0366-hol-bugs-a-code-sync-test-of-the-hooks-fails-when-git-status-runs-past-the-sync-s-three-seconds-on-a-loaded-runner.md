---
id: 0366-hol
title: A code-sync test of the hooks fails when git status runs past the sync's three seconds on a loaded runner
purpose: The plugin tests of code sync pass on a slow machine, so a pull request or a release does not fail for the runner's load.
type: bugs
status: complete
priority: "4"
effort: S
created: "2026-12-28T19:08:24.126Z"
updated: "2026-12-28T20:06:51.401Z"
started: "2026-12-28T19:08:39.436Z"
completed: "2026-12-28T19:56:43.219Z"
tags:
  - tests
  - ci
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/plugin/codesync_test.go
      - mind-palace/session/codesync/codesync.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A code-sync test of the hooks fails when git status runs past the sync's three seconds on a loaded runner

## Problem Statement

On 2026-12-28 the check `test (plugin)` of pull request 222 failed once: `--- FAIL: TestEventRelayLeavesCleanPushedContentToGitHub`, `codesync_test.go:534: hook.log reports a failure: … background listener capture: error: PostToolUse session=s-code: code sync: git status: context deadline exceeded`. The change under test touched only `session/redact`; a rerun of the job passed. The tests in `mind-palace/plugin/codesync_test.go` run the real hook, whose code sync has a budget of three seconds (`codesync.DefaultBudget`), and fourteen places assert that `hook.log` holds no failure (`noRelayLog`). On a loaded runner one `git status` took longer than the budget.

**Impact:** A pull request's checks or main's release run can fail for the load of the runner; main then shows a red run until someone runs the job again.

## Steps

### 1: Reproduce

Make the test fail on purpose (many runs in parallel under load, or a `git` on the PATH that sleeps), to see that the budget is the cause and which tests share it.

### 2: Fix

The tests must not depend on the speed of the machine: for example a budget that a test can set for the hook it starts, by a means a real run never sets by accident, while the budget itself stays under test where it is the subject. The product's budget does not change.

### 3: Verify

The repeated run under load passes.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./plugin`
- [x] VERIFY: The code-sync tests of the hooks pass many times in a row on a machine under load, where the old ones fail

## Files

- `mind-palace/plugin/codesync_test.go`
- `mind-palace/session/codesync/codesync.go`

## Work Log

### 2026-12-28T19:08:40.221Z - Started on 2026-12-28 by the lead, as 0356-wku was: a test that fails for the runner's load fails pull requests and release runs. An Opus agent reproduces it and fixes the tests in its own worktree; the product's budget does not change.

### 2026-12-28T19:39:45.845Z - Built by an Opus agent and reviewed by the lead. Cause, reproduced: with four copies of TestEventRelayLeavesCleanPushedContentToGitHub sharing a tenth of one CPU, 14 of 16 runs failed before and 0 of 16 after; lighter loads did not fail. Corrections to the first reading: besides the sync's budget of three seconds each git command has its own limit of two (gitTimeout in session/gitinfo), with the same message; the listener context-warm fails the same assertion; and a sync can come up short without a line in hook.log, so the tests of stored results were weak too. The fix: a package timescale with a constant Factor, 1 in every build and 20 with the build tag clued_test_timescale, which only the binary of the plugin tests is built with; the budgets of a hook run are multiplied by it. No flag, environment variable or configuration changes it, so there is no new entrypoint and an installed clued keeps its real budgets. The tests whose subject is a budget build a binary with the real ones. A new test shows that a git status of four seconds passes with the longer budgets and that a hanging or failing one is still reported. Sent back by the lead for one addition: a test that fails when anything that builds or ships the product names the tag. Not changed and said by the agent: the in-process tests of ./cli still run with the real budgets.

### 2026-12-28T19:50:11.605Z - The addition is in: TestNothingThatShipsIsBuiltWithTheTestTag reads the workflows, scripts, hooks, manifests, Dockerfiles and the Go code that is not a test, and fails when one names the tag or passes build tags to a Go build at all; the agent saw it fail on a scratch copy with the tag in the build script. Commit 675cf695, pull request 224; go test -race -count=1 ./plugin ./timescale passed on the final tree.

### 2026-12-28T19:56:41.208Z - Merged as 4dd74346 (pull request 224) on 2026-12-28 after all 19 checks passed, by the lead under Robbie's standing go-ahead for pull requests that pass their checks. Criterion 1: go test -race -count=1 ./plugin ./timescale passed on the final tree (plugin 352.971s) and in CI. Criterion 2: four copies of the code-sync test sharing a tenth of one CPU failed 14 of 16 runs before and 0 of 16 after; six related tests failed 4 of 18 before and 0 of 18 after. Left as it is and known: the plugin tests' normal paths no longer run against the real budgets, and the in-process tests of ./cli still do.

### 2026-12-28T20:06:51.400Z - Released in clued v1.2.100 on 2026-12-28.
