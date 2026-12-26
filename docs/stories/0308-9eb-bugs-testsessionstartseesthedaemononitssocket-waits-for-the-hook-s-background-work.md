---
id: 0308-9eb
title: TestSessionStartSeesTheDaemonOnItsSocket waits for the hook's background work
purpose: The test sometimes fails because its temporary folder is still written to when it is removed.
type: bugs
status: complete
priority: "4"
created: "2026-12-24T01:55:41.842Z"
updated: "2026-12-26T06:28:00.314Z"
started: "2026-12-26T05:20:53.977Z"
completed: "2026-12-26T06:28:00.048Z"
tags:
  - tests
  - hooks
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 174: https://github.com/robbiebyrd/clued/pull/174
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# TestSessionStartSeesTheDaemonOnItsSocket waits for the hook's background work

## Problem Statement

`hooks/session-start` starts `hooks/register-hooks --quiet` in the background, which writes below `$HOME`. The test in `mind-palace/plugin/socket_test.go` gives it a `t.TempDir()` as `$HOME` and ends when the hook does. When the background process still writes, removing the folder fails with "directory not empty", and so does the test. Other tests that run `session-start` with a `t.TempDir()` can fail the same way.

## Steps

### 1: Make it fail each time

Slow `register-hooks` down through the test's `PATH`, so that the removal always meets it.

### 2: Wait for the background work

A helper for the tests that run `session-start`: it waits until the processes that the hook started are gone before the folder is removed. The hook itself stays as it is.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race -count=30 -run 'TestSessionStart' ./plugin/` passes
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T05:20:54.638Z - 2026-12-26: started, on a branch of its own.

### 2026-12-26T06:16:59.464Z - 2026-12-26: finished on its branch. The cause is proven: register-hooks, which session-start leaves running, still writes while the test removes its home folder. The whole test suite runs before the pull request.

### 2026-12-26T06:28:00.314Z - 2026-12-26: merged (PR 174). Thirty rounds of the TestSessionStart tests passed with -race, and the whole race suite with MongoDB (122 packages). Thirty rounds take about ten minutes, which is Go's time limit: use -timeout 30m.
