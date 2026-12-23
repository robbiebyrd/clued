---
id: 0284-ydx
title: TestSessionStartStoredOnceLocal leaves its stand-in daemon running
purpose: Running the plugin tests leaves no processes behind.
type: bugs
status: complete
priority: "3"
created: "2026-12-23T06:21:32.401Z"
updated: "2026-12-23T06:37:25.812Z"
started: "2026-12-23T06:35:06.569Z"
completed: "2026-12-23T06:37:25.812Z"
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
    pull-request: https://github.com/robbiebyrd/clued/pull/108
progress:
  "1":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# TestSessionStartStoredOnceLocal leaves its stand-in daemon running

## Problem Statement

The subtest "daemon started by the hook" of `TestSessionStartStoredOnceLocal` (`mind-palace/plugin/session_start_test.go`, `fake-daemon.py` near line 86) has `hooks/session-start` launch a Python stand-in for `mind-palace session daemon`, detached, and never stops it. Every run of `go test ./plugin/` leaves one `python3 …/fake-daemon.py` process behind; its temp directory is deleted, so it is never reused.

**Issue:** Found while implementing 0228-wu4 step 1: `pgrep -fa fake-daemon.py` lists 55 processes whose paths are TestSessionStartStoredOnceLocaldaemon_started_by_the_hook*/001/fake-daemon.py.

**Impact:** Developer machines and long-lived CI runners pile up orphaned processes (55 on the dev host on 2026-12-23).

## Steps

### 1: Stop the stand-in when the subtest ends

Have the stand-in write its pid (or find it through the pid file the hook's daemon_pid reads) and kill it in t.Cleanup; or have the stand-in exit when its temp directory goes away.

## Acceptance Criteria

- [x] After `go test -count=1 -run TestSessionStartStoredOnceLocal ./plugin/`, `pgrep -f TestSessionStartStoredOnceLocal` finds nothing (test)
- [x] VERIFY: `cd mind-palace && go test ./plugin/`

## Work Log

### 2026-12-23T06:35:11.090Z - Fixed (2026-12-23), PR #108: the stand-in records its pid and the test's cleanup kills it, failing when it cannot. Three isolated runs leave no stand-in process; go test -race ./plugin/ passes.

### 2026-12-23T06:37:25.135Z - PR #108 merged (2026-12-23).
