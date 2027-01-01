---
id: 0393-cfu
title: A hook call builds its configuration for the repository of its event
purpose: Every hook call runs on the settings of the repository its event is in, renewed at a session start before any listener reads them.
type: feat
status: in_progress
priority: "3"
effort: L
created: "2027-01-01T04:50:48.324Z"
updated: "2027-01-01T19:29:44.551Z"
started: "2027-01-01T19:29:44.112Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 7
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/agenthook/dispatch.go
      - mind-palace/agenthook/dispatch_test.go
      - mind-palace/cli/hook_repo.go
      - mind-palace/cli/hook_repo_test.go
      - mind-palace/cli/hook_run.go
      - mind-palace/cli/hook_run_test.go
      - mind-palace/cli/session.go
      - mind-palace/cli/hook_prime.go
      - mind-palace/cli/hook_listeners.go
      - PROTOCOL.md
  stories:
    - ["0390-5ro", "depends"]
    - ["0391-idq", "depends"]
    - ["0392-pim", "depends"]
  plans:
    - ["0072-bp4", "included", ["3.2"]]
progress:
  "1":
    status: in_progress
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
---

# A hook call builds its configuration for the repository of its event

## Problem Statement

`hook run` loads the configuration before it has read the event, and for no folder. The design needs one order for every call: find the repository, renew the copy at a session start, build the configuration, run the listeners.

**Impact:** A fetch inside a listener would come too late for the listeners of the same call, and a session that works in two repositories would use one configuration for both.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 3.2, Step 1, in `agenthook` and in `cli` with a fake server.

### 2: Implement

`Dispatcher.Before`, and in `cli/hook_repo.go` `repoState`, `repoStore`, `repoFor`, `renewRepo`, `beforeListeners` and `ownSessionConfig`; `hook run` wires them.

### 3: Codex's time

`prime` no longer waits for a token of its own and gets 4 s; the deadline check adds the renewal's 2 s to a session start.

### 4: Measure

Time 20 runs of a tool hook call in remote mode before and after, and put both medians in the pull request.

### 5: PROTOCOL.md

Section 2.6: the order of a hook call and the new time limits, in the same commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./agenthook/ ./cli/ ./plugin/`
- [ ] VERIFY: `cd mind-palace && go test ./cli/ -run TestCodexSyncDeadlinesFitTheEntryTimeout`
- [ ] A session start without a copy uses the fresh answer in the same call
- [ ] A tool call sends no request to the server
- [ ] Two events with two working directories get the settings of their own repositories
- [ ] A config folder that can not be written leaves the machine's configuration and one line without content in hook.log
- [ ] Local mode sends nothing and reads no copy
- [ ] The pull request states the median time of a tool hook call before and after

## Files

- `mind-palace/agenthook/dispatch.go`
- `mind-palace/agenthook/dispatch_test.go`
- `mind-palace/cli/hook_repo.go`
- `mind-palace/cli/hook_repo_test.go`
- `mind-palace/cli/hook_run.go`
- `mind-palace/cli/hook_run_test.go`
- `mind-palace/cli/session.go`
- `mind-palace/cli/hook_prime.go`
- `mind-palace/cli/hook_listeners.go`
- `PROTOCOL.md`

## Work Log
