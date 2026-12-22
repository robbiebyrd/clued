---
id: 0254-vu6
title: Store operations and indexes for the agent_event fill
purpose: Let a service find hook events without a projection and set it exactly once.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:45.744Z"
updated: "2026-12-22T21:20:40.589Z"
started: "2026-12-22T21:14:26.839Z"
completed: "2026-12-22T21:20:40.589Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-2
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 18
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0253-g1t", "depends"]
  plans:
    - ["0038-vw4", "included", ["2.1"]]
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

# Store operations and indexes for the agent_event fill

## Problem Statement

`session.Store` can only write under `enrichments.<name>`; the fill job needs a top-level field set conditionally. MongoDB cannot build a partial index on a missing field, so the scan uses a full index on `agent_event.v`.

The full task, with interfaces, test names and exact values, is section 2.1 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Failing `sessiontest` cases

`HookEventsWithoutPagesByID`, `SetHookEventFieldIfAbsentWritesOnce`, `HookEventFieldOperationsRefuseOtherFields`, remote returns `ErrUnsupported`.

### 2: Implement on both stores

Only `agent_event` is accepted; decorators pass both through.

### 3: Indexes

`{agent_event.v, _id}`, `{account_id, agent_event.kind, created_at}`, `{account_id, agent_event.tool.files.path}`, `{account_id, agent_event.tool.kind, created_at desc}`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/...`
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test ./session/mongosession/`

## Work Log

### 2026-12-22T21:14:29.541Z - Started early (force): plan 0037-krm still in final review; 2.1 runs in worktree clued-wt-hooks-p2 on top of 1.1.

### 2026-12-22T21:20:39.419Z - Implemented 5ea0de7, reviewed clean. Criterion 2 ran against the private mongo:7 on 27018 (27017 is another service's mongod): passed, Mongo cases executed (27 s).
