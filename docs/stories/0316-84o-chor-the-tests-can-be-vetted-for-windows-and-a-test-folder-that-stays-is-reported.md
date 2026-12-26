---
id: 0316-84o
title: The tests can be vetted for Windows, and a test folder that stays is reported
purpose: go vet for Windows stops at one test file, and one test helper hides that its folder could not be removed.
type: chor
status: complete
priority: "4"
created: "2026-12-26T10:00:20.056Z"
updated: "2026-12-26T16:03:31.797Z"
started: "2026-12-26T10:00:23.715Z"
completed: "2026-12-26T16:03:31.420Z"
tags:
  - tests
  - ci
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 183: https://github.com/robbiebyrd/clued/pull/183
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The tests can be vetted for Windows, and a test folder that stays is reported

## Problem Statement

`GOOS=windows go vet ./...` ends with an error, because `plugin/codex_daemon_start_test.go` uses `syscall.Kill` and has no build tag; its neighbour `daemon_stop_test.go` has one. `socktest.Dir` drops the error of its `os.RemoveAll`, which `t.TempDir` reports.

**Impact:** On Windows the tests of `plugin` do not compile. A test that leaves a process writing in its folder passes, and the folder stays in the temporary folder. The released programs are not affected.

## Steps

### 1: Build tag

`//go:build unix` in that file, and a step in the lint job that vets for Windows.

### 2: The helper

`socktest.Dir` reports the error, with a test.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && GOOS=windows go vet ./...`: no report, and the lint job of CI runs it
- [x] VERIFY: `cd mind-palace && go test -race ./session/daemonsock/...`: a folder that cannot be removed fails the test
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T10:00:26.134Z - 2026-12-26: checked against the current code before it was written down, and started on a branch of its own.

### 2026-12-26T16:03:31.797Z - 2026-12-26: merged (PR 183). The whole race suite with MongoDB passed (123 packages).
