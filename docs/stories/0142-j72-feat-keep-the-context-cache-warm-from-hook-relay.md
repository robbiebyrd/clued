---
id: 0142-j72
title: Keep the context cache warm from hook relay
purpose: Renders are fast in remote mode without a resident process.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-15T19:16:39.250Z"
updated: "2026-12-16T16:19:10.740Z"
started: "2026-12-16T15:41:40.318Z"
completed: "2026-12-16T16:19:10.740Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 13
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/ctxsource/warm.go
      - mind-palace/cli/hook_relay.go
      - mind-palace/collect/prime/prime.go
      - mind-palace/collect/ctxsource/warm_test.go
      - mind-palace/cli/hook_relay_test.go
  stories:
    - ["0138-7jj", "depends"]
  plans:
    - ["0014-tqk", "included", ["6.1"]]
    - ["0013-r1f", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
---

# Keep the context cache warm from hook relay

## Problem Statement

Remote mode runs no daemon. `hook relay` already runs per event in the background and can refresh what is stale at its end.

This is section 6.1 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

`Warm` collects only sources with `Warm` true that are stale; it does nothing when `WarmedAt` is under 2 s old; two at once collect once. `WarmRoot`, a table: the six events give the root, `CwdChanged` gives `new_cwd`, every other event and a relative or missing `cwd` give `ok == false`. The relay warms after code sync, skips it when its budget is spent, and still exits 0 with a line in `relay.log` when it fails.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/ctxsource/ ./cli/ -run 'Warm|Relay'`

### 3: Implement

Events: `SessionStart`, `UserPromptSubmit`, `PostToolUse`, `CwdChanged`, `FileChanged`, `Stop`. Budget: what is left of the relay's, at most 2 s.

### 4: Run the tests and see them pass

`go test -race ./collect/... ./cli/`

### 5: Commit

`git commit -s -m "hook relay: keep the context cache warm"`

## Acceptance Criteria

- [x] The relay refreshes last, within what is left of its budget and at most 2 s
- [x] No clued process is left running after a hook
- [x] The PR, plans, stories and session are not looked up when warming
- [x] VERIFY: `cd mind-palace && go test -race ./collect/... ./cli/`

## Files

- `mind-palace/collect/ctxsource/warm.go` - new
- `mind-palace/cli/hook_relay.go` - changed
- `mind-palace/collect/prime/prime.go` - changed
- `mind-palace/collect/ctxsource/warm_test.go` - tests
- `mind-palace/cli/hook_relay_test.go` - tests

## Work Log
