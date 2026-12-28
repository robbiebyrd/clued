---
id: 0347-bd3
title: A process that a reviewer CLI starts in its own process group outlives a review's timeout
purpose: A review that times out leaves nothing running.
type: bugs
status: complete
priority: "4"
effort: S
created: "2026-12-28T14:47:22.138Z"
updated: "2026-12-28T17:45:46.813Z"
started: "2026-12-28T16:15:34.668Z"
completed: "2026-12-28T16:33:23.628Z"
tags:
  - review
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/process_unix.go
      - mind-palace/planreview/process_windows.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A process that a reviewer CLI starts in its own process group outlives a review's timeout

## Problem Statement

At the timeout the command ends the reviewer's process group. A process that the CLI started in a group of its own is not in it.

**Impact:** Such a process keeps running after the review, with whatever the CLI gave it.

## Steps

### 1: Reproduce

A fake CLI that starts a child in a new session, and a test that finds it after the timeout.

### 2: Decide

End it too where the system allows it, for example as a subreaper on Linux, or state the limit in the guide.

### 3: Windows

What a job object does there; compiled and vetted, not run.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview`
- [x] [MANUAL] After a timeout no process that the reviewer started remains, or the guide states the limit

## Files

- `mind-palace/planreview/process_unix.go`
- `mind-palace/planreview/process_windows.go`

## Work Log

### 2026-12-28T16:15:10.054Z - Started on 2026-12-28 by an Opus agent on branch fix/0347-reviewer-process-group, from main at 1a87126d (clued v1.2.88). The lead reviews, pushes and opens the pull request.

### 2026-12-28T16:28:50.407Z - Built by an Opus agent and reviewed by the lead; commit 70d7dd5d on fix/0347-reviewer-process-group, pull request 206. Step 1: TestTimeoutWithADetachedChild now starts the child in a session of its own and requires it to be gone after the timeout; it failed before the fix. Step 2, the choice: no process-wide setting. Before the kill, the processes below the CLI are looked up (/proc on Linux, ps on macOS), stopped so that they start no others, looked up again until none is new, and killed with the group. Only what descends from that CLI counts, and TestEndOfOneReviewerLeavesTheOther shows that a second reviewer goes on. A child subreaper was turned down: it changes the whole process and does not say whose orphan a process is. Not reached, and stated in docs/plans-and-stories.md and PROTOCOL.md: a process outside the group whose own parent has ended (a double fork), one of another user, and those outside the group when the processes can not be listed within a second. Step 3, Windows: the code is unchanged, taskkill /T follows the tree and misses a process whose parent has ended; a job object was not built, because os/exec can not start a process inside a job. Windows and macOS were compiled and vetted, not run. A possible next step, not built: a marker variable in each run's environment, looked up in /proc, would also find a double fork on Linux.

### 2026-12-28T16:33:21.908Z - Merged on 2026-12-28 as 4a52e8e1, pull request 206, after all 19 checks passed. Criteria: go test -race ./planreview passed on the agent's machine (124.9 s) and in CI; TestTimeoutWithADetachedChild shows that a child in a session of its own is gone after the timeout, and the guide and PROTOCOL.md state what is not reached.

### 2026-12-28T17:45:46.813Z - Released in clued v1.2.89.
