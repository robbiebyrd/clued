---
id: 0257-tub
title: FileEvents and BashEvents return typed rows from agent_event
purpose: Make file history, peers and command search see Codex events, one row per file touched.
type: feat
status: complete
priority: "2"
effort: L
created: "2026-12-22T16:27:49.426Z"
updated: "2026-12-22T23:05:49.931Z"
started: "2026-12-22T21:38:18.451Z"
completed: "2026-12-22T22:04:27.657Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-5
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 22
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0256-8hy", "depends"]
    - ["0220-52i", "included"]
  plans:
    - ["0038-vw4", "included", ["3.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# FileEvents and BashEvents return typed rows from agent_event

## Problem Statement

`FileEvents` and `BashEvents` filter on `tool_name: "Bash"`, `PostToolUse` and `tool_input.file_path` and return raw documents. A Codex patch can touch several files in one event, and `HookEventIDsByToolUse` filters Claude Code's `tool_use_id`.

The full task, with interfaces, test names and exact values, is section 3.1 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Replace the `sessiontest` cases

The cases of plan 0038-vw4 section 3.1 Step 1: a three-file Codex patch gives three rows with their own counts; unmeasured post and pre writes give none; `PathRe`; Codex shell commands; a Codex event found by `call_id`.

### 2: `FileRow`, `CommandRow` and both stores

Mongo by aggregation (`$unwind` of `agent_event.tool.files`, v2 enrichment entries picked by path); memsession the same in Go.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/memsession/ ./session/sessiontest/`
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test ./session/mongosession/`

## Work Log

### 2026-12-22T22:04:26.314Z - Task 3.1 implemented 684c01e, reviewed clean (0 Critical/Important, 9 Minor deferred to the final review), merged into the readers trunk as 8fbc5e5. Criteria 1-2 ran on 8fbc5e5 with Mongo on 127.0.0.1:27018 (memsession, sessiontest, mongosession, query, remotesession): all ok.

### 2026-12-22T23:05:49.931Z - Changed by the whole-branch review of plan 2 (fix F1, commit eba3447): FileEvents now returns a tool.post row for a changing op whether or not edit-diff-stats-v2 measured it (zero lines, no span until measured); the sessiontest case 'an unmeasured post Write gives no row' became 'gives one row with zero lines and no span', plus a metadata-only Codex apply_patch case (one row per file, zero lines). Reason: under metadata-only capture a Codex patch is never measured, and after the upgrade nothing is measured until the v2 backfill ends, so the old rule hid Codex edits from file history and peers.
