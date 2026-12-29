---
id: 0383-sle
title: In local mode a restart forgets an excluded folder that only a hook event named
purpose: A session that was in an excluded folder stays out of the store across a restart of the daemon, also when no transcript line names the folder.
type: bugs
status: complete
priority: "3"
effort: M
created: "2026-12-29T05:33:32.196Z"
updated: "2026-12-29T12:03:28.005Z"
started: "2026-12-29T05:36:07.848Z"
completed: "2026-12-29T12:03:28.005Z"
tags:
  - privacy
  - daemon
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
      - mind-palace/session/daemon/transcriptgate.go
      - mind-palace/session/daemon/codexgate.go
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
---

# In local mode a restart forgets an excluded folder that only a hook event named

## Problem Statement

The daemon keeps in memory only which sessions are excluded. Since 0377-xdd it reads a session's transcripts before it stores the first thing of the session in a run, which finds a folder that a line names. A folder that only a hook event named is in no transcript, and the event itself was dropped, so after a restart nothing says that the session was there: its later events and lines from another folder are stored. In remote mode 0379-yer keeps such folders in a marker file. Whether a Codex session in local mode is in the same case is to be checked: its gate reads the session's files in each run and keeps nothing either. Found by the agent on 0379-yer on 2026-12-29 by reading the code, not reproduced.

**Impact:** After a restart of the daemon a session that the user excluded can be stored from then on. It needs a session of which only a hook event, and no transcript line, named the folder, so it is rare.

## Steps

### 1: Decide

For Robbie. On 2026-12-29 Robbie chose for 0377-xdd to read the transcript and not to keep a file of excluded sessions. This case cannot be found by reading a transcript, so it needs something kept on disk, or it stays and the guide says so.

### 2: Reproduce

A failing test with a second daemon over the same store and transcripts, for Claude Code and for Codex.

### 3: Build

As decided.

### 4: Docs

PROTOCOL.md and the capture guide in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test, or a sentence in the guide, shows what a restarted daemon does with a session whose excluded folder only a hook event named, as decided

## Files

- `mind-palace/session/daemon/transcriptgate.go`

## Work Log

### 2026-12-29T05:33:39.128Z - Filed on 2026-12-29 at about 05:35 UTC on Robbie's word, which also asks to work it beside the other. It waits for step 1: what it needs goes against Robbie's choice for 0377-xdd to keep nothing on disk, so the lead asks first.

### 2026-12-29T05:36:05.401Z - Decided by Robbie on 2026-12-29 in the question dialog: a small marker file. Only for a session whose excluded folder an event named, the daemon writes a private file with that folder, as the hooks do in remote mode; to read the transcript stays the main check. Not chosen: to leave it with a sentence in the guide, to park it.

### 2026-12-29T05:36:10.132Z - Started on 2026-12-29 at about 05:40 UTC with the Opus agent that built the marker of remote mode, in its own worktree, branch fix/0383-daemon-marker, on top of the held branch of 0377-xdd and 0379-yer at b0e2efbe. It gets its own pull request after that branch has merged. It runs beside 0382-1bf.

### 2026-12-29T06:14:58.609Z - Decided by Robbie on 2026-12-29 in the question dialog, after the lead corrected that the files are not rare (nearly every session that starts in an excluded folder gets one): keep the marker as built, and clean up in a story of its own, . Built by the agent as 6ac993aa and accepted by the lead; it is now put on top of 0382-1bf, with one marker type for both. Also decided: the trace of a session that cannot be judged in time goes to the collector as today, in both modes, and the documents say so.

### 2026-12-29T06:15:53.498Z - The story for the clean-up, whose id is missing in the entry before, is 0385-lwb. The lead sent one fault back to the agent: with an unreadable marker folder a Claude Code event waits, but the lines of its transcript are stored.

### 2026-12-29T06:37:47.537Z - Put on top of 0382-1bf by the agent as 2526322b, with one marker type for both modes and both agents; the fault with the unreadable marker is fixed (eight cases, all failed before). The race suite with plugin and the MongoDB suites pass. Reviewed by the lead, rebased on main at v1.2.114 as 88e8f605, pull request opened on 2026-12-29 at about 06:40 UTC. Left: a context prime report that names no agent, run in an excluded subfolder for a Codex session.

### 2026-12-29T12:03:27.098Z - Merged as 4c68a332 (pull request 240, 19 checks passed) and released in v1.2.115 on 2026-12-29 at 06:52 UTC; all jobs of the release run passed.
