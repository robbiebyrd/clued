---
id: 0407-jft
title: The rules for a repository's settings move out of cli
purpose: The rules that decide what a call may send, and when its data waits, live in a package under session, and cli only translates.
type: chor
status: complete
priority: "3"
effort: M
created: "2027-01-02T05:22:44.501Z"
updated: "2027-01-02T15:36:56.177Z"
started: "2027-01-02T06:37:35.089Z"
completed: "2027-01-02T07:40:58.950Z"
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
    status: complete
  "2":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./cli/ ./plugin/`
- [x] VERIFY: `cd mind-palace && go test -race ./...`
- [x] No assertion of a test in `cli/` changed, and the recorded requests and `hook.log` lines of the five states are the same before and after
- [x] The new package imports neither `cli` nor cobra, and `cli/` holds no decision about what waits, what lasts or what a command refuses
- [x] `docs/agents/working-on-clued.md` no longer names these rules as being in `cli/`, and the package is in the map of `mind-palace/README.md`
- [x] PROTOCOL.md is unchanged

## Files

- `mind-palace/session/repocall/`
- `mind-palace/cli/hook_repo.go`
- `mind-palace/cli/session_repo.go`
- `mind-palace/cli/session_strictest.go`
- `mind-palace/cli/session_texts.go`
- `mind-palace/README.md`
- `docs/agents/working-on-clued.md`

## Work Log

### 2027-01-02T07:40:44.733Z - Built in the worktree on branch feat/0072-phase-4 (one commit, ed44c7f3, on 060efb9c, which is the release v1.2.122 with the five commits of task 4.1). The rules by which a hook call, a command and an MCP server take the settings of their repository are now in mind-palace/session/repocall, one file for each responsibility: call.go (the step before the listeners, what waits and what goes on), place.go (the repository of a folder), renew.go (asking the server and what a call does with the outcome), state.go (the state of a repository for a call and the strictest settings), stores.go (the store for the data of a folder and the one that takes the strictest settings at each write), settle.go and command.go (what a command does before it stores or sends, and the configuration of a process that is no hook), texts.go (the rule for commands that make a text from sessions), load.go, report.go and repocall.go (the value that a process holds, Process, and Host, through which cli hands over the clock, the log, the sender, the environment and the config). cli/hook_repo.go lost about 1,000 lines and cli/session_repo.go about 500; session_strictest.go and session_texts.go moved whole. cli keeps the flags, the wiring, the printing and the exit codes. The package imports neither cli, server, sessionmcp nor cobra, and a test guards that. Nothing a user can see changed: PROTOCOL.md, hooks/ and go.mod are untouched. How that was checked: before the first move the implementer recorded, with the built binary against a local stub server and a temporary config folder, the requests and the hook.log lines of 23 states (no settings anywhere, a copy that masks, git missing, git refusing the folder, a config folder that can not be written, a folder that the server excludes, local mode and more), each twice to learn what differs between two runs of the same binary; after the move the recordings match, apart from the order of requests within one step and one race that the old binary has too (a made-up session with one id in two project folders, where the stub keeps the last of two writes). 69 of the 77 test files of cli are byte-identical; the other 8 follow the new names, and two tests of a single function moved with it. New tests in the package, with real git checkouts, a real config folder, the real copy store and the real redactor, for the decisions that only a whole hook run covered: what waits, what goes out under the strictest settings for each reason that lasts, what a command refuses and why, an answer in hand that could not be kept, a call with no place to wait. The task review (spec met, approved, no Critical or Important finding) applied the renames by script to the four old files and compared every declaration with its new one, and found its own build of the commit byte-identical to the recorded binary. Checks: go test -race -count=1 for every package with MongoDB (the implementer, and the controller on ed44c7f3), gofmt, go vet also with GOOS=windows, go build. Left for the next task's first commit: the comment on the exported fields of Process (only NoRefresh is the entrypoint's to set; the others are exported for the tests of cli and must not be set by cli), two small functions in cli/hook_relay.go that still decide (which folder an event counts for; that nothing goes by folder on a machine that is not linked), one row of the table of lasting reasons, two old names in failure messages, and two files missing from the README's row. Left for the review of the phase: many names are exported only because tests of cli call them.

### 2027-01-02T15:36:56.177Z - Merged with phase 4 of plan 0072-bp4 in pull request #254 (squash dba844f6) and released as v1.2.123 on 2027-01-02. The commit ids that earlier entries name are those of the branch before it was rebased and squashed. After the review of the whole phase (plan 0072-bp4, "The review of the phase and its wave") eight commits followed; what they changed for this story is in that paragraph. The release run failed once on a test of timing that phase 3 had made tight (story 0408-a0j) and passed when the job was run again.
