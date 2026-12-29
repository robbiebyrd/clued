---
id: 0375-msv
title: A session has no record when an event from an excluded folder comes while its first record is written
purpose: Decide what a session keeps when it enters an excluded folder before its record is stored, and make the daemon do that.
type: bugs
status: pending
priority: "3"
effort: S
created: "2026-12-29T02:54:28.623Z"
updated: "2026-12-29T02:54:28.623Z"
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
    status: pending
  "2":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./session/...`
- [ ] VERIFY: A test shows what the store holds of a session whose second event comes from an excluded folder before its record is written, as decided

## Files

- `mind-palace/session/redact/store.go`
- `PROTOCOL.md`

## Work Log
