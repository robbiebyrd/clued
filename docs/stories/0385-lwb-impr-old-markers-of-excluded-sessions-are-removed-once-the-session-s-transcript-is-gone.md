---
id: 0385-lwb
title: Old markers of excluded sessions are removed once the session's transcript is gone
purpose: The private files that say a session was in an excluded folder do not stay on disk for good.
type: impr
status: complete
priority: "4"
effort: S
created: "2026-12-29T06:15:47.993Z"
updated: "2026-12-29T14:41:17.811Z"
started: "2026-12-29T06:44:48.804Z"
completed: "2026-12-29T14:41:17.811Z"
tags:
  - privacy
  - excludePaths
  - remote-mode
  - daemon
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/exclusion/marker.go
      - mind-palace/session/catchup/exclusion.go
      - mind-palace/session/catchup/codexstate.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Old markers of excluded sessions are removed once the session's transcript is gone

## Problem Statement

Since 0379-yer (remote mode) and 0383-sle (local mode) clued writes `<session>-excluded.json`, or `codex-<hash>-excluded.json`, for nearly every session that starts in a folder under `excludePaths`, since its first hook event names the folder. The file holds the folder's path and stays until clued is uninstalled, as does its lock file. Decided by Robbie on 2026-12-29 in the question dialog on 0383-sle: keep the markers, and delete those whose transcript no longer exists on disk, in both modes.

**Impact:** The paths of excluded folders and the ids of sessions in them pile up in a private folder on the user's machine. Nothing leaves the machine.

## Steps

### 1: Say when a marker is of no use

A session whose transcript files are gone can still send hook events, when it is running or resumed, and an event of it can wait in the write-ahead log. A session that has only begun has no transcript yet. Say for both agents when a marker can go without letting its session back in; an age as a second condition is allowed. For Codex the file name has a hash of the id, and a rollout file can be compressed or archived.

### 2: Build

Remove such markers and their lock files, in local and remote mode, at a moment that delays no hook. A transcript folder that cannot be read, or is not there at all, removes nothing.

### 3: Docs

PROTOCOL.md and the capture guide in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./cli`
- [x] VERIFY: A marker whose session has no transcript left is removed in both modes; one of a session that has a transcript, has just begun, is running or has a waiting event stays, and so do all when the transcript folder cannot be read

## Files

- `mind-palace/session/exclusion/marker.go`

## Work Log

### 2026-12-29T06:15:49.551Z - Filed on 2026-12-29 on Robbie's decision in the question dialog on 0383-sle (keep the marker, and clean up). It starts once 0383-sle has merged, since that moves the marker to session/exclusion.

### 2026-12-29T06:44:50.286Z - Started on 2026-12-29 at about 06:45 UTC with the Opus agent that built the markers, in a worktree of its own on main at 4c68a332, now that 0383-sle has merged.

### 2026-12-29T12:03:29.253Z - The agent stopped before building: no transcript found does not say that it is gone, since clued can look in another folder than the session's (another CLAUDE_CONFIG_DIR or CODEX_HOME, a changed projectsDir). Decided by Robbie on 2026-12-29 in the question dialog: the marker gets one more field, a hash of the transcript folder in which clued last saw the session; a marker goes only when its transcript was seen in the present folder, is gone, and the session has been silent for 30 days. Not chosen: no clean-up, a clean-up without the field. Decided by the lead: of Codex's archived_sessions only the file names are listed, and all Codex markers stay while a compressed rollout exists.

### 2026-12-29T12:34:54.580Z - Built by the agent as c292c068 on main at v1.2.115, not pushed; reviewed and accepted by the lead. The race suite passes but for one old test that fails by chance, which is 0386-qcd; the MongoDB suites pass, those of cli run by the lead. It waits for 0381-r55, which changes the same marker code, and is rebased then.

### 2026-12-29T14:40:55.762Z - Rebased over 0381 by the lead (two conflicts, both sides kept; two test files moved to the new rule type), pull request 243, 19 checks passed, no alerts, merged as 87388cad. The race suite and the MongoDB suites passed on both stories together.

### 2026-12-29T14:41:16.847Z - Released in v1.2.118 at 2026-12-29T14:40:38Z; all jobs of the release run passed.
