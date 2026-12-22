---
id: 0243-nl0
title: peer-guard and stop-guard on neutral input
purpose: Let peer-guard and stop-guard take agent-neutral input so they run for any agent.
type: impr
status: complete
priority: "2"
effort: S
created: "2026-12-22T16:27:32.642Z"
updated: "2026-12-22T17:07:43.228Z"
started: "2026-12-22T17:00:36.550Z"
completed: "2026-12-22T17:07:43.228Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-2
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 4
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0238-qbl", "depends"]
    - ["0231-9nr", "included"]
  plans:
    - ["0037-krm", "included", ["3.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# peer-guard and stop-guard on neutral input

## Problem Statement

`PeerGuard.CheckPeers` and `CheckStop` take Claude Code's JSON shapes and return Claude Code's decision JSON.

The full task, with interfaces, test names and exact values, is section 3.2 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Convert the tests

Build `PeerCall` and `StopCall`; expected context and reason strings unchanged. Add `TestPeerGuardWarnsForEveryFileOfACodexPatch`.

### 2: Implement

`PeerCall`, `CheckPeers` returning the context string, `StopCall`, `CheckStop` returning `*StopVerdict`; delete the Claude-shaped types.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./hookguard/`

## Work Log

### 2026-12-22T17:00:38.220Z - Implemented (10d5cec, merged 8d494e6); review approved. go test ./hookguard/ still fails on TestPeerGuardIgnoresOtherToolsAndPathsOutsideARepository, which also fails on untouched main (pre-existing); criterion left open until that test is fixed or ruled out.

### 2026-12-22T17:07:40.666Z - Correction: the hookguard failure TestPeerGuardIgnoresOtherToolsAndPathsOutsideARepository was not a code bug; an empty stray /tmp/.git made every temp path look like it was inside a repo. With it removed go test ./hookguard/ passes.
