---
id: 0407-jft
title: The rules for a repository's settings move out of cli
purpose: The rules that decide what a call may send, and when its data waits, live in a package under session, and cli only translates.
type: chor
status: in_progress
priority: "3"
effort: M
created: "2027-01-02T05:22:44.501Z"
updated: "2027-01-02T06:37:36.618Z"
started: "2027-01-02T06:37:35.089Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 8
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/repocall/
      - mind-palace/cli/hook_repo.go
      - mind-palace/cli/session_repo.go
      - mind-palace/cli/session_strictest.go
      - mind-palace/cli/session_texts.go
      - mind-palace/README.md
      - docs/agents/working-on-clued.md
  stories:
    - ["0406-c1b", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.0"]]
progress:
  "1":
    status: in_progress
  "2":
    status: pending
---

# The rules for a repository's settings move out of cli

## Problem Statement

Phase 3 built the rules for a repository's settings in `cli/` (`hook_repo.go`, `session_repo.go`, `session_strictest.go`, `session_texts.go`): which repository a folder is in, when a call's data waits or goes out under the strictest settings, what a command does before it stores, and the rule for commands that make a text. The repository's own rule is that business rules live in `service/`, `session/` and `hookguard/`, and that `cli/` only translates. The review of phase 3 counted about 2,100 lines against it, and the next tasks add to the same files.

**Impact:** Rules that decide what leaves a machine can only be tested through a whole hook run, and each later task makes the move larger.

## Steps

### 1: Pin the behaviour

Step 1 of plan 0072-bp4, section 4.0: the tests and the recorded requests and `hook.log` lines of five states, before the first move.

### 2: Move the rules

Steps 2 to 5: function by function into `mind-palace/session/repocall/`, with tests in the package for the decisions that only a hook run covers, and the two documents.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/... ./cli/ ./plugin/`
- [ ] VERIFY: `cd mind-palace && go test -race ./...`
- [ ] No assertion of a test in `cli/` changed, and the recorded requests and `hook.log` lines of the five states are the same before and after
- [ ] The new package imports neither `cli` nor cobra, and `cli/` holds no decision about what waits, what lasts or what a command refuses
- [ ] `docs/agents/working-on-clued.md` no longer names these rules as being in `cli/`, and the package is in the map of `mind-palace/README.md`
- [ ] PROTOCOL.md is unchanged

## Files

- `mind-palace/session/repocall/`
- `mind-palace/cli/hook_repo.go`
- `mind-palace/cli/session_repo.go`
- `mind-palace/cli/session_strictest.go`
- `mind-palace/cli/session_texts.go`
- `mind-palace/README.md`
- `docs/agents/working-on-clued.md`

## Work Log
