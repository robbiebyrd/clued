---
id: 0255-yty
title: The agent_event fill job and session migrate agent-events
purpose: Give every hook event stored before the decorator, or by an older writer, its projection.
type: feat
status: in_progress
priority: "2"
effort: M
created: "2026-12-22T16:27:47.622Z"
updated: "2026-12-22T21:36:07.861Z"
started: "2026-12-22T21:25:49.830Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-3
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 20
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0254-vu6", "depends"]
  plans:
    - ["0038-vw4", "included", ["2.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# The agent_event fill job and session migrate agent-events

## Problem Statement

Events stored before plan 0037-krm, and events an older daemon writes to a shared MongoDB, have no `agent_event` and would be invisible to the moved readers. The job is idempotent and reruns on an interval; no lease, no cursor, no HTTP route.

The full task, with interfaces, test names and exact values, is section 2.2 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

The six filler tests of plan 0038-vw4 section 2.2 Step 1, including two fillers at once and the daemon serving while the filler is blocked.

### 2: `Filler.Pass` and `Run`; `ProjectDoc`

Batch 500, interval 10 minutes; the decorator and the filler share one rule.

### 3: Starters

The daemon (local stores only), `server.Clued`'s run path, `mind-palace session migrate agent-events [--requeue-skipped]`.

### 4: Measure Clued Cloud

Document count and one pass's time on a copy of that size, recorded in the plan; tick the design's open question.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./agenthook/... ./session/daemon/ ./server/ ./cli/`
- [ ] [MANUAL] `mind-palace session migrate agent-events` on the local store ends with a second run reporting `filled 0`
- [ ] [MANUAL] Clued Cloud's `hook_events` count and pass time are recorded in plan 0038-vw4

## Work Log

### 2026-12-22T21:36:07.861Z - Task 2.2 implemented (2d8123f fold-ins, aa145a6 filler), reviewed clean (0 Critical/Important, 13 Minor deferred to the final review). Criterion 1 ran with and without the Mongo suites on 127.0.0.1:27018: all ok. Criteria 2 (local migrate run) and 3 (Clued Cloud sizing, plan Step 5 skipped) stay open.
