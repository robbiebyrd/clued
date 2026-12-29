---
id: 0374-3qt
title: 'The daemon''s test of a Claude Code session in an excluded folder can fail: no trace is sent'
purpose: 'The test passes every time, or the daemon loses no trace: the release job is not stopped by it again.'
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-29T01:26:29.737Z"
updated: "2026-12-29T03:13:19.201Z"
started: "2026-12-29T02:31:33.078Z"
completed: "2026-12-29T03:00:32.042Z"
tags:
  - tests
  - daemon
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
      - mind-palace/session/daemon/daemon.go
      - mind-palace/session/daemon/codexgate.go
      - mind-palace/session/otel/export.go
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The daemon's test of a Claude Code session in an excluded folder can fail: no trace is sent

## Problem Statement

On 2026-12-28 the run of the workflow `Mind palace` for the merge of 0372-7u2 to main (a2d65689) failed in the job `test (1)`: `TestAClaudeCodeSessionThatWasInAnExcludedFolder/gate_true` in `session/daemon` reported `no trace is sent` after its wait of 5 seconds (`codex_test.go:961`), so the release job was skipped and no version was published until the job was run again. The same tree had passed the pull request's checks, the merge changed nothing in `session/daemon`, and on a checkout of that commit the test passed 400 times with the race detector and 150 times on one CPU. The whole subtest took 5.02 s, of which 5 s are the wait: everything before the wait took about 20 ms, so the machine was not slow. The trace was not sent at all, or far later than usual (a run takes about 0.1 s). `Daemon.exportTrace` sends nothing when `hasLeft` says the session was in an excluded folder, when `ExportSession` finds no span that was not sent before, or when it fails (logged only).

**Impact:** A merge to main can fail to release, and the next merge then releases two changes under one version. If the cause is in the daemon and not in the test, the trace of a session is sometimes not sent.

## Steps

### 1: Find the cause

Make it fail: many runs of the whole package with the race detector, with `-cpu 1,2,4` and under load, and with the log of the daemon shown in the test. Say which of the three ways sent nothing, and whether the test or the daemon is wrong.

### 2: Fix

Fix the cause where it is. A longer wait is no fix unless slowness is shown to be the cause.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race -count=200 -run TestAClaudeCodeSessionThatWasInAnExcludedFolder ./session/daemon`
- [x] VERIFY: The cause is named in the work log, with a run that failed before the fix and passes after it, or with what was tried when no run could be made to fail

## Files

- `mind-palace/session/daemon/codex_test.go`
- `mind-palace/session/daemon/daemon.go`

## Work Log

### 2026-12-29T01:33:50.629Z - Filed by the lead on 2026-12-29 from the failed release run of the 0372-7u2 merge (workflow Mind palace on a2d65689, job test (1)). The job passed when it ran again and v1.2.106 was published at 01:33 UTC. Not started: its stress runs wait until the agent on 0373-xli, which runs timing tests on the same machine, has finished.

### 2026-12-29T02:31:35.411Z - Started by the lead on 2026-12-29, without a new question to Robbie, as 0366-hol was: a test that stops a release. An Opus agent works in its own worktree, branch fix/0374-trace-test, on main at v1.2.106. What the lead read before: ingest.Handle stores an event before the hook is answered; the Codex gate lets an event of Claude Code through at once unless hasLeft says its session was in an excluded folder; exportTrace sends nothing when hasLeft is true, when ExportSession finds no new span, or when it fails, which is only logged.

### 2026-12-29T02:54:27.598Z - Cause found by an Opus agent and confirmed by the lead on 2026-12-29: the test raced with its own fixture. The first event is answered while the session's record is still written in the background, after the git lookup; the test sent the event from the excluded folder at once; when the store knew the session as excluded before the record was written, it dropped the record, and the export ended with session not found (logged by the daemon, which the test did not show). The Codex gate plays no part: both subtests fail the same way. Runs with the race detector: the test in 24 processes at once, 21,600 repeats, failed in 39 of 48 runs before and in none after; with a git lookup of 20 ms and without the new wait it fails every time (the lead: 5 of 5), with the wait it passed 100 of 100. Fix, in the test only (one commit, 159b6406, pull request 232): it waits for the store after the first event, its git lookup takes 20 ms so that the wait is needed, and a missing trace is reported with the daemon's log. The daemon is not changed: what a real session keeps in that window is Robbie's to decide and has its own story. Seen beside it and not looked into: TestRunGivesUpOnALockNeverReleased failed in 1 of 24 runs of the whole package under heavy load (8 at once, -cpu 1,2,4).

### 2026-12-29T03:00:29.980Z - Merged as 94181d7e (pull request 232) on 2026-12-29 after all its checks passed (18; it changes no docs, so the docs check does not run), under Robbie's standing word that a pull request which passes its checks may be merged. Criterion 1: the test passed 200 times with the race detector on the agent's tree and 100 times on the lead's. Criterion 2: the cause is in the entry above, with the runs that failed before and pass after. The daemon's window is story 0375-msv, which waits for Robbie's decision.

### 2026-12-29T03:13:19.201Z - Released in clued v1.2.108 on 2026-12-29 at 03:08 UTC; the lead watched the release run to its end.
