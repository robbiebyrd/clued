---
id: 0379-yer
title: In remote mode a Claude Code session is stored again once it leaves an excluded folder
purpose: In remote mode, as in local mode, nothing more is sent of a Claude Code session that was in a folder under excludePaths.
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-29T04:27:09.394Z"
updated: "2026-12-29T06:24:15.224Z"
started: "2026-12-29T04:27:12.815Z"
completed: "2026-12-29T06:24:15.223Z"
tags:
  - privacy
  - remote-mode
  - excludePaths
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/hook_relay.go
      - mind-palace/session/catchup/catchup.go
      - mind-palace/session/catchup/state.go
      - mind-palace/session/catchup/codexstate.go
      - mind-palace/session/redact/store.go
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

# In remote mode a Claude Code session is stored again once it leaves an excluded folder

## Problem Statement

In remote mode no daemon runs: each hook is a process of its own (`cli/hook_relay.go`), and the store's memory of excluded sessions (`redact.Store.excluded`) ends with it. So a Claude Code session is judged event by event and batch by batch: once it leaves the excluded folder, its hook events and the transcript lines written from then on are sent to the server, and a session that began in the folder is stored from the moment it leaves it. Found by the agent on 0377-xdd on 2026-12-29: confirmed for the lines with a scratch run of `catchup.Run` (1, 1, then 2 lines stored), read in the code for the events. Nothing from inside the folder is sent. The server does not see what the hooks held back, so its own `excludePaths` do not help. A Codex session is not in this case: its catch-up keeps in its state folder that the session was in an excluded folder (`codex-<hash>-excluded.json`), and its hook events ask that state first (`relayMayStore`).

**Impact:** In remote mode `excludePaths` keeps out what a session does inside the folder, not the session: what it says and does after it left, which can quote what it read there, reaches the server.

## Steps

### 1: Decide

Decided by Robbie on 2026-12-29 in the question dialog: 0377-xdd is held until remote mode is fixed too, so that one release closes both. Chosen by the lead for the design: the relay reads the transcript before it sends, as the daemon's gate of 0377-xdd does, and keeps how far it read and what it found in the catch-up state that each session already has, since a hook has no memory; a marker of its own, as Codex has, only if that state cannot hold it.

### 2: Reproduce

A failing test with one relay run for each hook: a session that was in the folder and left it, and one that began in it.

### 3: Build

On the branch of 0377-xdd, in `session/`: before a hook event of a Claude Code session is sent, the relay knows whether the session's transcript and those of its subagents name an excluded folder, by the store's own rule for a line (`redact.Store.LineExcluded`). Of an excluded session nothing more is sent: no event, line, blob or trace. The mark holds for the rules it was made with. An event that cannot be judged in its time waits in the write-ahead log, as an event of Codex does. Measure what a hook costs more.

### 4: What stays

A server with its own excludePaths, which forgets with a restart; `session backfill` and the other commands that write from a process of their own. Say what each does.

### 5: Docs

PROTOCOL.md and the capture guide in the same commit: the sentences that 0377-xdd wrote about remote mode change.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./cli`
- [x] VERIFY: A test runs one relay for each hook: of a session that left an excluded folder, and of one that began in it, nothing more reaches the store, neither an event nor a line nor a blob
- [x] VERIFY: A session that was in no excluded folder is sent as before, and the time a hook takes more is measured for a small and for a large transcript

## Files

- `mind-palace/cli/hook_relay.go`
- `mind-palace/session/catchup/catchup.go`
- `mind-palace/session/catchup/state.go`

## Work Log

### 2026-12-29T04:27:14.268Z - Filed and started on 2026-12-29 at about 04:40 UTC by Robbie's answer in the question dialog (hold 0377 until both work). The agent on 0377-xdd goes on with it on the same branch, fix/0377-excluded-across-a-restart, so that one pull request and one release hold both. Design chosen by the lead, not put to Robbie: the relay reads the transcript before it sends and keeps what it found in the catch-up state that each session already has. Robbie chose for the daemon to read the transcript and not to keep a file of excluded ids; a hook has no memory, so here what was read is kept where the catch-up already keeps how far it read.

### 2026-12-29T05:24:59.778Z - Built by the Opus agent for the hooks as c6ae9312 on the branch of 0377-xdd, not pushed. What the hooks find is kept in the session's catch-up state (looked) and in a marker file of its own (<session>-excluded.json, with the folders that events named, so that a change of excludePaths does not let the session back in; this came from an automated review). Reviewed by the lead and accepted, but not ready: session backfill, which runs at every session start in both modes, undoes it. Reproduced by the lead: it stores the record of a session that began in an excluded folder (its project path, decoded from the folder's name, does not match the glob), and the whole main transcript of a session that is excluded by a subagent only. The agent changes backfill on the same branch. Its full race run and the MongoDB suite failed in tests that use a port that was given back, while the port holders of 0378-3e3 ran; both are to be repeated without them before the merge.

### 2026-12-29T05:36:10.571Z - The backfill part is built by the agent as b0e2efbe: a session is judged by its transcript and those of its subagents, and in remote mode by what the hooks keep, before its record is stored; an excluded one is left out whole. The lead reviews it and runs the full race suite and the MongoDB suite, which the agent did not run because the port holders of 0378-3e3 were up. Found by the agent and not changed: session import stores the record of a session of which only a later line names an excluded folder.

### 2026-12-29T05:54:49.391Z - In pull request 238 with 0377-xdd, on 2026-12-29 at about 05:57 UTC. The backfill commit is reviewed and accepted by the lead. The story of session import is 0384-g7e.

### 2026-12-29T06:14:59.167Z - Decided by Robbie on 2026-12-29 in the question dialog: when a session ends and it cannot be told in time whether it was in an excluded folder, its trace goes to the collector of otelEndpoint as today. Raised three times by an automated review. Not chosen: to hold it back.

### 2026-12-29T06:24:13.409Z - Merged as fe56d340 (pull request 238, 19 checks passed) and released in v1.2.113 on 2026-12-29; all jobs of the release run passed. The race suite of the module and the MongoDB suite pass on the merged tree.
