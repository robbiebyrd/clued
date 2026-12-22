---
id: 0241-ro0
title: 'agenthook dispatcher: ordered listeners, budget, contained failures, self-detach'
purpose: Run every listener of an event in one process and always print one well-formed reply.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:30.493Z"
updated: "2026-12-22T17:03:03.369Z"
started: "2026-12-22T17:02:21.988Z"
completed: "2026-12-22T17:03:03.369Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-4
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 6
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0240-vkv", "depends"]
  plans:
    - ["0037-krm", "included", ["2.4"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# agenthook dispatcher: ordered listeners, budget, contained failures, self-detach

## Problem Statement

Nothing runs listeners yet. The dispatcher must keep a failing or slow listener from affecting the others, never write anything but the reply to stdout, and on Codex (where hooks are synchronous and SessionEnd times out after 1 s) hand background work to a detached child.

The full task, with interfaces, test names and exact values, is section 2.4 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

The eleven dispatcher tests of plan 0037-krm section 2.4 Step 1 (priority and budget, timeout named in the user message, panic, error, background never writes stdout, Codex detach, `CLUED_NO_CAPTURE`, undecodable payload, 16 MiB payload, no `os.Chdir`).

### 2: `Dispatcher.Run`

Read up to `MaxPayload` (16 MiB), decode, select, run sync listeners in order under their deadlines, cut context to the budget, merge, lower, encode, write once.

### 3: `DetachSelf` and `adapters.Default()`

Detach files adapted from upstream with headers.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./agenthook/...`

## Work Log

### 2026-12-22T17:02:13.532Z - Implemented on branch agent-hooks (96760db, fix round 3dddfef + 6fea199); review approved after one fix round (top-level recover, cancellation vs timeout, BackgroundDetacher interface, licence scan of adapters/agenthooktest). go test -race ./agenthook/... passes. Parked: TestResultAtDeadlineIsKept depends on a 5 ms grace (flaky on loaded CI); DeadlineExceeded returned by a listener is logged as error.
