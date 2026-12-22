---
id: 0247-omx
title: event-relay wraps hook run; SessionStart captured in both modes
purpose: Capture every event, SessionStart included, through the dispatcher without losing one while the binary is missing.
type: impr
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:38.559Z"
updated: "2026-12-22T18:34:01.198Z"
started: "2026-12-22T18:12:03.537Z"
completed: "2026-12-22T18:34:01.198Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-7
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 11
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0246-yi6", "depends"]
  plans:
    - ["0037-krm", "included", ["5.2"]]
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

# event-relay wraps hook run; SessionStart captured in both modes

## Problem Statement

`hooks/event-relay` posts to the daemon itself with bash, jq and curl, and `SessionStart` is not captured at all in local mode. The wrapper adds a shim and Go start to each of 28 events, which must be measured.

The full task, with interfaces, test names and exact values, is section 5.2 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing plugin tests

`TestEventRelayWrapperPostsThroughHookRun`, `TestEventRelayWrapperFallsBackToWALWithoutBinary`, `TestSessionStartStoredOnceLocal` (daemon up, and started by the hook), `TestSessionStartStoredOnceRemote`.

### 2: Edit `hooks/event-relay` and `hooks/session-start`

The wrapper keeps the `CLUED_NO_CAPTURE` exit and `CLUED_MEMORY=off` stamping and falls back to the WAL; `session-start` pipes the payload to `hook run --agent claude-code --background` once the daemon answers or its wait bound expires.

### 3: Benchmark the background path

Today's relay against the wrapper, 20 runs, medians recorded. More than 50 ms slower: keep the curl post for capture in local mode and call `hook run --background` only where another background listener applies, with a test.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin/`
- [x] [MANUAL] Background-path medians are recorded in plan 0037-krm

## Work Log

### 2026-12-22T18:33:46.165Z - Implemented (7f78d31, fix adb4038); review approved, no Critical/Important. Fix restored remote-mode memory runs at session.end/compact.pre for both agents. Wrapper benchmark: old 182.0/179.4/181.2 ms vs wrapper 182.6/165.7/169.7 ms (PostToolUse, 20 runs). Parked: session-start has no WAL fallback when the shim cannot run (old behaviour had none either); no config-file memory.engine=off remote subtest; no timeout around hook run in the wrapper (async, so Claude never waits); a crash after capture adds a WAL duplicate (accepted).
