---
id: 0393-cfu
title: A hook call builds its configuration for the repository of its event
purpose: Every hook call runs on the settings of the repository its event is in, renewed at a session start before any listener reads them.
type: feat
status: complete
priority: "3"
effort: L
created: "2027-01-01T04:50:48.324Z"
updated: "2027-01-02T06:55:56.535Z"
started: "2027-01-01T19:29:44.112Z"
completed: "2027-01-01T20:17:08.125Z"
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

- [x] VERIFY: `cd mind-palace && go test -race ./agenthook/ ./cli/ ./plugin/`
- [x] VERIFY: `cd mind-palace && go test ./cli/ -run TestCodexSyncDeadlinesFitTheEntryTimeout`
- [x] A session start without a copy uses the fresh answer in the same call
- [x] A tool call sends no request to the server
- [x] Two events with two working directories get the settings of their own repositories
- [x] A config folder that can not be written leaves the machine's configuration and one line without content in hook.log
- [x] Local mode sends nothing and reads no copy
- [x] The pull request states the median time of a tool hook call before and after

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

### 2027-01-01T20:16:53.709Z - Built in the worktree on branch feat/0072-phase-3 (commits 4c25bb33 and 6e4beded on 61b7a071). One step runs before the listeners of every hook call (agenthook's Dispatcher.Before, cli/hook_repo.go): on a machine that is linked to a server it finds the repository of the event, at a session start asks the server for its settings, and lays the copy over the machine's own configuration for everything the listeners then do; local mode returns at once. Nothing is asked for a folder that the machine's own excludePaths cover. The whole step has a hard 2 seconds (the request inside 1.8 s, so that a server that hangs still leaves the copy applied); a step that hangs or panics is abandoned and the listeners run with the machine's own configuration, with one line in hook.log. A session start is now 2 s for the step, 3 s for the status review and 4 s for the prime report, 9 s in all, within Codex's 10 s; hooks/hooks.json is unchanged. Measured on a PreToolUse Edit call against a local stub server: about 7 to 8 ms more per call (medians 49.5 ms before, 57.8 ms after). Review (task): one important finding, a hang in the step (a blocking config read, a git child that keeps the pipe open) blocked the whole hook without limit, reproduced with the built binary; fixed in one round (the step in a goroutine of its own with a hard limit, reposettings.Root through internal/realpath) and re-reviewed: addressed, no new critical or important finding; no secret in a log, no request in local mode, no torn copy. What the task brought up and later tasks close: data of another repository that a hook sends (sections 3.4 and 3.5 of the plan). Checks on 6e4beded: gofmt, vet (also windows), build, go test -race for agenthook, cli, plugin, session/reposettings and internal pass.

### 2027-01-02T06:55:56.535Z - After the review of the whole phase (plan 0072-bp4, "The review of the whole phase, as built"; released as v1.2.122), one criterion above no longer says what a hook does. A config folder that can not be written is a reason that lasts: the data then goes out under the strictest settings this machine has of any repository, with one line in hook.log for the session, and not under the machine's own configuration alone. A reason that can pass (git does not answer in time, a held lock) still makes the data wait. The step before the listeners has 2 s, and prime has 4 s at a session start.
