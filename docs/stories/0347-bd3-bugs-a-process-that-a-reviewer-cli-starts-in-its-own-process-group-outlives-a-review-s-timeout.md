---
id: 0347-bd3
title: A process that a reviewer CLI starts in its own process group outlives a review's timeout
purpose: A review that times out leaves nothing running.
type: bugs
status: pending
priority: "4"
effort: S
created: "2026-12-28T14:47:22.138Z"
updated: "2026-12-28T14:47:22.138Z"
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
    status: pending
  "2":
    status: pending
  "3":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview`
- [ ] [MANUAL] After a timeout no process that the reviewer started remains, or the guide states the limit

## Files

- `mind-palace/planreview/process_unix.go`
- `mind-palace/planreview/process_windows.go`

## Work Log
