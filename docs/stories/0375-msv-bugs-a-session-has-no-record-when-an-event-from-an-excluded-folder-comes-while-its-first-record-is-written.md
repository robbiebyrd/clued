---
id: 0375-msv
title: A session has no record when an event from an excluded folder comes while its first record is written
purpose: Decide what a session keeps when it enters an excluded folder before its record is stored, and make the daemon do that.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-29T02:54:28.623Z"
updated: "2026-12-29T04:04:43.734Z"
started: "2026-12-29T03:20:05.110Z"
completed: "2026-12-29T04:04:43.734Z"
tags:
  - daemon
  - privacy
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/redact/store.go
      - mind-palace/session/ingest
      - mind-palace/session/daemon/daemon.go
      - PROTOCOL.md
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# A session has no record when an event from an excluded folder comes while its first record is written

## Problem Statement

The daemon answers a hook before the record of a new session is stored: the record is written in the background, after the git lookup. When an event from an excluded folder (`excludePaths`) arrives in that time, the store marks the session as excluded and then drops the record, as it drops everything that follows of an excluded session (`redact.Store.UpsertSession`). The events that were stored before it stay, without a record of their session: the session is not found, it is in no list, and its trace is not sent (the daemon logs `OpenTelemetry export failed … session not found`). Found on 2026-12-29 by the agent on 0374-3qt, where a test met this window; read from the code and shown in that test, not seen with a real session. The time is short: one git lookup at the first event of a session.

**Impact:** The first events of such a session are stored but cannot be reached through their session. Nothing more is stored or shown than the rule allows, so no promise of `excludePaths` is broken.

## Steps

### 1: Decide

Robbie decides, because either way changes what is stored of a session that entered an excluded folder: (a) the record is still written when the session was first seen outside the folder, so that what was stored before the folder can be found and its trace is sent; (b) nothing is written, and what was stored before the mark is removed, so that no event is left without a session; (c) it stays as it is and the guide says so.

### 2: Build

Reproduce with a test that holds the first record back (a slow git lookup, as in `TestAClaudeCodeSessionThatWasInAnExcludedFolder`), then build what was decided in `session/`. PROTOCOL.md 11.1 and `docs/session-capture.md` in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows what the store holds of a session whose second event comes from an excluded folder before its record is written, as decided

## Files

- `mind-palace/session/redact/store.go`
- `PROTOCOL.md`

## Work Log

### 2026-12-29T03:20:00.067Z - Decided by Robbie on 2026-12-29 in the question dialog: write the record. The record is still written when the session was first seen outside the excluded folder, so that this rare timing gives what the usual order gives: what was stored before the folder can be found and its trace is sent. Not chosen: to remove what was stored before, to leave it with a sentence in the guide, to park it. What must stay: nothing that comes from the excluded folder or after it is stored, and a session that began in the folder gets no record.

### 2026-12-29T03:20:06.879Z - Started on 2026-12-29 with an Opus agent in its own worktree, branch fix/0375-record-of-a-session-that-left, on main at f6807678 (v1.2.108).

### 2026-12-29T03:49:44.503Z - Built by the Opus agent in one commit, 393645eb, pull request 234 opened on 2026-12-29 at about 03:50 UTC. The ingest announces a session's first record to the store before it stores the first event (session.Announcer, redact.Store.AnnounceSession); when a later hook event excludes the session, the store takes that one record, once, only as announced and only when there is none. An event's last-seen write now waits for the first record. Before: the daemon test with the folder's event sent at once failed 160 of 160, the ingest test 400 of 400; after: 0 of 960 and 0 of 480 under load. Reviewed by the lead: lint for Linux and Windows, go test -race ./session/... ok, the daemon test 100 times and the new tests 60 times ok, docs tests ok. Read by the lead in the code: the daemon's transcript reader waits for the first record before its first line, so a line cannot take the announcement back in the window. Open with Robbie before the merge: after a restart the first event the daemon sees counts as the session's first, so a session that began in the folder before the restart can get this record in the window, as the usual order already stores it.

### 2026-12-29T03:54:02.903Z - Decided by Robbie on 2026-12-29 in the question dialog, on the restart case: merge as built. After a restart the short window does what the usual order does already. Not chosen: to let the record through only when the daemon saw the session's own start event outside the folder, and to hold the merge. The gap behind it (the marks are kept in memory only) is its own story, by Robbie's second answer: file and fix it.

### 2026-12-29T03:56:20.075Z - Pull request 234 merged on 2026-12-29 at about 04:00 UTC as 722d419c, by squash, with 19 checks passed and no open code scanning alert. The lead watches the release run on main to its end.

### 2026-12-29T04:04:40.967Z - Released in clued v1.2.109 on 2026-12-29 at 04:03 UTC. The lead watched the run on main to its end: both test jobs, the binaries, the image and the release passed at the first try. Clued Cloud needs no pin for this story: neither the hosted server nor the module's server package uses the ingest service, so nothing it does changes; its pin is raised with 0377-xdd. What stays: a server with its own excludePaths still drops a record that reaches it after an event from the folder, and the marks live in the process (0377-xdd).
