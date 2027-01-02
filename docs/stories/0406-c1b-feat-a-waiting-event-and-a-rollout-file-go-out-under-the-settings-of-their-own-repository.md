---
id: 0406-c1b
title: A waiting event and a rollout file go out under the settings of their own repository
purpose: What a hook sends for another repository is masked and stored as that repository's settings say.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T20:07:34.674Z"
updated: "2027-01-02T06:56:01.033Z"
started: "2027-01-01T20:54:30.635Z"
completed: "2027-01-02T00:20:16.041Z"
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
      - mind-palace/session/ingest/ingest.go
      - mind-palace/session/ingest/replay.go
      - mind-palace/session/catchup/codex.go
      - mind-palace/cli/hook_relay.go
      - mind-palace/cli/hook_repo.go
      - mind-palace/cli/session.go
      - PROTOCOL.md
  stories:
    - ["0405-uof", "depends"]
  plans:
    - ["0072-bp4", "included", ["3.5"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# A waiting event and a rollout file go out under the settings of their own repository

## Problem Statement

A hook replays every event that waits in the write-ahead log and sends what is new in Codex's other rollout files, through the store it built from the configuration of its own repository. Data of another repository would miss that repository's `redactAtCapture`, `redactPatterns` and `captureContent`.

**Impact:** A repository set to metadata-only capture would have the content of its waiting events stored, whenever a hook in another repository sends them.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 3.5, Step 1.

### 2: Implement

`StoreFor` in `ingest.Service` and `catchup.Codex`, `storeFor` in `cli` with one store for each repository in a process and the limits on git's time; PROTOCOL.md.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/ingest/ ./session/catchup/ ./cli/ ./plugin/`
- [x] VERIFY: `cd mind-palace && go test -race ./...`
- [x] A waiting event of another repository reaches the server masked and without content when that repository's copy says so, and the hook's own event as its own repository says
- [x] A rollout file of another repository is sent through the store of its folder
- [x] Nothing of a session is stored when one of its waiting events names an excluded folder
- [x] Local mode is unchanged: `StoreFor` is nil there
- [x] A waiting event or a rollout file whose repository can not be told waits as it is, and the others go on
- [x] A call on a linked machine that can not tell its repository holds its capture back: the event waits in the write-ahead log, nothing else is sent, the guards still run, and the next call that can tell sends what waited

## Files

- `mind-palace/session/ingest/ingest.go`
- `mind-palace/session/ingest/replay.go`
- `mind-palace/session/catchup/codex.go`
- `mind-palace/cli/hook_relay.go`
- `mind-palace/cli/hook_repo.go`
- `mind-palace/cli/session.go`
- `PROTOCOL.md`

## Work Log

### 2027-01-02T00:20:02.355Z - Built in the worktree on branch feat/0072-phase-3 (ten commits on 5db539c4, head 6c185b78). On a machine that is linked to a server, each piece of session data now goes out under the settings of the repository it belongs to, or waits. A hook's event goes by the folder of its call, which a waiting event keeps in its line of events.wal (the field clued_folder, never stored with the event). A transcript line goes by the folder it was written in (its cwd, or the relocatedCwd of a relocated line), the first lines by the first line that names a folder. A file of a session (a tool result, a file history copy, a subagent's meta file) goes by the line that refers to it and waits for that line: at most ten minutes for the result of a call, 30 seconds for a file that no line names. A Codex rollout file goes by the folders its lines name. Data whose folder can never be told goes out under the strictest of what the machine's copies ask (reposettings.Store.Strictest). A session that left its repository once counts as moved from then on, also when the move could not be told. Before a hook sends something of another repository without an answered copy it asks the server once (1.8 s at most); the hook's own repository is asked again while its copy has no answer. The data waits when the server could not be asked now, when its answer could not be kept, when git does not answer or fails beside a .git, when the decisions about checkouts or a copy cannot be read, and when it cannot be told whether the machine excludes the folder. With a git that fails, a checkout is known only when the repository's own configuration names the project and a decision for it is recorded at that folder. A login that changes during a call ends the call: nothing more of it is sent. Local mode, a machine that is not linked and a folder outside any repository are untouched. Reviewed in two parts, then one fix round with nine items and a scoped re-review: all addressed. Checks on the head: gofmt, vet (also for Windows), build, the whole suite with the race detector and MongoDB (132 packages). What is left for the phase's review is on its list, among it: a machine whose hooks cannot run git stops capturing with a word only in hook.log; a file written just before a session's last hook is sent only when the session is resumed; a failure of the question for the origin other than a timeout still counts as no origin.

### 2027-01-02T06:56:01.033Z - After the review of the whole phase (plan 0072-bp4, "The review of the whole phase, as built"; released as v1.2.122), the criterion that a waiting event or a rollout file whose repository can not be told waits holds only for a reason that can pass. For a reason that lasts (git is not on the agent's PATH, git refuses the folder, the config folder can not be written) it goes out under the strictest settings this machine has of any repository, by the owner's decision. What this machine keeps of the settings and can not read (a damaged copy, a repositories folder of another user) still makes it wait, named with what ends it.
