---
id: 0135-uu5
title: Engine that collects only what is stale
purpose: A render is fast when nothing changed and never shows an old value.
type: feat
status: complete
priority: "3"
effort: L
created: "2026-12-15T19:16:31.541Z"
updated: "2026-12-15T20:19:55.039Z"
started: "2026-12-15T20:10:33.785Z"
completed: "2026-12-15T20:19:55.039Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 6
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/ctxsource/engine.go
      - mind-palace/collect/ctxsource/engine_test.go
  stories:
    - ["0134-qal", "depends"]
    - ["0133-i1r", "depends"]
  plans:
    - ["0014-tqk", "included", ["2.2"]]
    - ["0013-r1f", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
---

# Engine that collects only what is stale

## Problem Statement

Something has to compare each requested source with the cache, collect the stale ones side by side within a budget, and hide what it could not confirm.

This is section 2.2 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

With fake sources that count calls and a fake clock: `TestFreshEntryIsNotCollected`; `TestChangedFingerprintCollects`; `TestExpiredMaxAgeCollects` (at exactly the maximum age too); `TestClockMovedBackCollects` (a `CollectedAt` in the future is expired); `TestAlwaysIsNeverCached`; `TestOnlyNamedSourcesRun`; `TestFailureExposesNoOldValue` (a cached value exists, its fingerprint changed and `Collect` fails: state `Unavailable`, every data field zero, `Error` `timeout` for a deadline); `TestPanicIsUnavailable`; `TestSourcesRunSideBySide` (three sources of 100 ms finish within 250 ms); `TestFingerprintIsTakenBeforeCollecting` (a source whose fingerprint changes during `Collect` is collected again next time); `TestLockedCacheStillAnswers`.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/ctxsource/ -run Engine`

### 3: Implement

Only `Fresh` values are cached. A goroutine that outlives the budget is abandoned and its result dropped. Write the cache once, after all sources answered; a failed write is ignored.

### 4: Run the tests and see them pass

`go test -race ./collect/ctxsource/`

### 5: Commit

`git commit -s -m "context: engine that collects only what is stale"`

## Acceptance Criteria

- [x] Only the named sources run, side by side
- [x] A source that fails or runs out of time is `unavailable` with every data field empty, even when an old value is cached
- [x] A value that changed while it was being collected is collected again next time
- [x] VERIFY: `cd mind-palace && go test -race ./collect/ctxsource/`

## Files

- `mind-palace/collect/ctxsource/engine.go` - new
- `mind-palace/collect/ctxsource/engine_test.go` - tests

## Work Log
