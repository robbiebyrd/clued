---
id: 0382-1bf
title: In remote mode a change of excludePaths voids the marker of an excluded Codex session
purpose: A Codex session stays out of the store after a change of excludePaths as long as a folder it was in is still excluded.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-29T05:33:31.600Z"
updated: "2026-12-29T06:32:08.440Z"
started: "2026-12-29T05:33:35.375Z"
completed: "2026-12-29T06:32:08.440Z"
tags:
  - privacy
  - remote-mode
  - codex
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
      - mind-palace/session/catchup/codexstate.go
      - mind-palace/session/catchup/codex.go
      - mind-palace/session/catchup/exclusion.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# In remote mode a change of excludePaths voids the marker of an excluded Codex session

## Problem Statement

In remote mode the hooks keep in `codex-<hash>-excluded.json` that a Codex session was in an excluded folder. `codexRun.isExcluded` takes the marker only while its version and its hash of `excludePaths` are the present ones, and the marker keeps no folder. After any change of `excludePaths` the session's files are looked through again, which finds a folder that a line names, but not one that only a hook event named. Such a session is sent again although its folder is still excluded. The same flaw was found in the marker for Claude Code sessions in the work on 0379-yer and corrected there: that marker keeps the folders that events named. Found by reading the code on 2026-12-29, not reproduced.

**Impact:** After an unrelated change of `excludePaths` the later events and lines of an excluded Codex session can reach the server. It needs a session whose rollout files do not name the folder, so it is rare.

## Steps

### 1: Reproduce

A failing test: a Codex session that only a hook event put into an excluded folder, then a change of `excludePaths` that still covers the folder, with one relay run for each hook.

### 2: Build

The marker keeps the folders that events named, with the rules of the Claude Code marker of 0379-yer, and without a second copy of that logic where it can be shared. A marker that an older clued wrote, a damaged one and one that cannot be read never let the session through. Say how an older clued reads a new marker.

### 3: Docs

PROTOCOL.md in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/catchup ./cli`
- [x] VERIFY: After a change of excludePaths that still covers the folder nothing more is sent of the Codex session; after one that no longer covers it the session is judged by its files

## Files

- `mind-palace/session/catchup/codexstate.go`

## Work Log

### 2026-12-29T05:33:37.911Z - Filed and started on 2026-12-29 at about 05:35 UTC on Robbie's word (once you've filed the two new stories, work them concurrently if possible), with an Opus agent in its own worktree, on top of the held branch of 0377-xdd and 0379-yer at c6ae9312, whose marker it follows. It gets its own pull request after that branch has merged.

### 2026-12-29T05:49:57.205Z - Built by the Opus agent as 792ff3a9 on top of c6ae9312, not pushed. The gap is real: with one relay run for each hook, a Codex session that only an event put into an excluded folder was sent again after a change of excludePaths that still covered it. The marker keeps the folders that events named, by the same code as the marker of Claude Code sessions. Decided by Robbie on 2026-12-29 in the question dialog: a marker that a released version wrote, which has no folder, is treated as today after a change of excludePaths (the session's files are looked through again), and the documents say so; not chosen: to keep such sessions out for good. Left: an older clued that reads a new marker still lets the session through after a change of the rules. The lead reviews it; its pull request follows that of 0377-xdd and 0379-yer.

### 2026-12-29T05:56:27.205Z - Amended by the agent to 59878e7c after the lead's review: hooks that name different folders at once no longer lose one of them, since a marker of either agent is written under a short lock of its own (at most 250 ms, else the event waits in the write-ahead log). Its test keeps 3 of 17 folders without the lock and all 17 with it. The agent's race runs of session/catchup, session/agents/codex, session/daemon, session/wal and cli and the new tests 30 times are ok; the full race suite and the MongoDB suite are not run yet. Reviewed and accepted by the lead. Left: a released clued that runs at the same moment writes Codex markers without the lock. It is rebased and gets its pull request once 238 has merged; 0383-sle moves the same marker code to session/exclusion, so the second of the two takes over the lock of the first.

### 2026-12-29T06:15:56.941Z - The whole race suite but plugin, the MongoDB suite and the docs tests pass on the tree of main with this commit. Rebased on main as 93e0c65f; pull request 239 opened on 2026-12-29 at about 06:20 UTC.

### 2026-12-29T06:32:06.257Z - Merged as 8243b9f8 (pull request 239, 19 checks passed) and released in v1.2.114 on 2026-12-29; all jobs of the release run passed.
