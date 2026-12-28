---
id: 0356-wku
title: 'A test of excluded Codex sessions fails now and then: an event is stored after its file said the session was excluded'
purpose: The test passes every time, or the race it shows in the daemon is closed.
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-28T17:04:11.267Z"
updated: "2026-12-28T17:45:53.248Z"
started: "2026-12-28T17:09:52.739Z"
completed: "2026-12-28T17:30:25.334Z"
tags:
  - capture
  - privacy
  - tests
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/daemon/codex_test.go
      - mind-palace/session/daemon/codexgate.go
      - mind-palace/session/daemon/codex.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: rejected
---

# A test of excluded Codex sessions fails now and then: an event is stored after its file said the session was excluded

## Problem Statement

`TestNoEventOfAnExcludedCodexSessionIsStored` in `session/daemon` fails now and then at `codex_test.go:746` with "an event after its file said it is stored". Seen on 2026-12-28: once in a local full run while 0354-he4 was built, 4 times in 120 loaded runs of a clean copy of the commit of 0346-4b9, and once on main in the run of the merge of pull request 207 (sub-test `memsession`, job `test (1)`), where it kept the release from being made until the job was run again. The test writes a line into a rollout file that says the session's working folder is excluded, and then sends a hook event of that session; the event must not be stored. It is not known whether the test asks too early or the daemon has a race in which such an event is stored.

**Impact:** A release is skipped at random until someone runs the job again. If the race is in the daemon, a hook event of a Codex session in an excluded folder can be stored, against what `excludePaths` promises.

## Steps

### 1: Reproduce

Make the failure come often enough to study (`-race -count`, load), and find what stored the event: the gate (`codexgate.go`), the watch (`codex.go`), or the write-ahead log's flush.

### 2: Root cause

Say whether the daemon stores an event that it must not, or the test counts something else. No fix before this is known.

### 3: Fix

The daemon if it is at fault, with a test that fails every time before the fix; else the test. A fix that changes what `excludePaths` promises is Robbie's decision first.

### 4: Guide and protocol

Only if the behaviour changes.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race -count=200 ./session/daemon -run TestNoEventOfAnExcludedCodexSessionIsStored` passes, also under load
- [x] VERIFY: The work log names the root cause, and a test shows that no hook event of a Codex session is stored once its file says the session was in an excluded folder

## Files

- `mind-palace/session/daemon/codex_test.go`
- `mind-palace/session/daemon/codexgate.go`
- `mind-palace/session/daemon/codex.go`

## Work Log

### 2026-12-28T17:09:55.155Z - Filed and started by the lead on 2026-12-28 without asking first: the test failed on main in the run of the merge of pull request 207 and kept the release from being made until the job was run again. An Opus agent looks for the root cause on branch fix/0356-excluded-codex-event. It was told to stop and report if the right fix changes what excludePaths promises; that would be Robbie's decision.

### 2026-12-28T17:21:55.092Z - Root cause, found by an Opus agent and reviewed by the lead: only the test was wrong. The daemon stores the live state of a hook event (SessionStateChanged, livestate.go) in the background, after it has answered the hook (ingest.go queueState, daemon.go Detach). The test counted the stored records before and after each event it sent, so the late state record of the event before, which was allowed, could land between the two counts of the next one. In all 25 failures that were dumped the store held exactly two records, the first permitted event and its state record; no event sent after the file named the excluded folder was stored. The gate did not run out of time and the write-ahead log flushed nothing. Fix: the test's helper waits for the daemon's background work after each event (settle; no sleep, no retry), commit 9ef9e380, pull request 213. With the state write held back on purpose the old test failed 20 of 20 and the fixed one 0 of 20; with the gate changed to allow everything the fixed test failed 20 of 20. Under load 52 of 1,800 runs failed before and 0 of 1,800 after. Step 4 is skipped: no behaviour changed. One thing read and not reproduced: redact.Store checks whether a session is excluded and then writes, without a lock across both, so a write that is past the check when another goroutine marks the session would still land.

### 2026-12-28T17:30:24.567Z - Merged on 2026-12-28 as 502098a4, pull request 213, after all its checks passed. Criteria: go test -race -count=300 ./session/daemon -run TestNoEventOfAnExcludedCodexSessionIsStored passed with 8 other test processes beside it, and 0 of 1,800 runs failed under load where 52 of 1,800 had; the root cause is in the entry above, and the fixed test shows that no hook event of a Codex session is stored once its file says the session was in an excluded folder (it fails 20 of 20 times when the gate allows everything).

### 2026-12-28T17:45:53.248Z - In clued v1.2.92 (a test only).
