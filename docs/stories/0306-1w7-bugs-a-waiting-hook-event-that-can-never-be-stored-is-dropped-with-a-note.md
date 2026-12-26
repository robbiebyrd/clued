---
id: 0306-1w7
title: A waiting hook event that can never be stored is dropped with a note
purpose: Such an event stays in events.wal and is sent again at every replay.
type: bugs
status: complete
priority: "3"
created: "2026-12-24T01:55:34.882Z"
updated: "2026-12-26T08:00:15.863Z"
started: "2026-12-26T05:58:07.812Z"
completed: "2026-12-26T08:00:07.815Z"
tags:
  - capture
  - hooks
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 178: https://github.com/robbiebyrd/clued/pull/178
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# A waiting hook event that can never be stored is dropped with a note

## Problem Statement

`wal.Flush` keeps every event whose insert fails, whatever the reason. One that no MongoDB document can hold (a key with a NUL, nested too deep, too large) fails every time. Seen with MongoDB: after three replays a file with one such event of each of the first two kinds and one good event still holds the two. The daemon tries them every 60 seconds, and in remote mode every hook does, within its 5 second budget. Transcript lines of this kind are already passed with a note (`session.ErrTooLarge`).

## Steps

### 1: Test first

A file with an event with a NUL in a key, one nested too deep, one too large and a good one: after one replay the good one is stored and the file is empty.

### 2: Refuse such an event by kind

`InsertHookEvent` returns `session.ErrTooLarge` for it in the MongoDB store, as `lineModel` does for a line, and the session API answers it so that a client can tell it from a store that is down. An older server's answer keeps the event waiting, as today.

### 3: Drop it with a note

The replay, and the first insert, drop it and log one line with the session and the event's name, without content. PROTOCOL.md says so.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=… go test -race ./session/ingest ./session/mongosession ./session/remotesession ./server/sessionapi`: an event that no document can hold is dropped with one log line and leaves nothing in the file, locally and through a server
- [x] VERIFY: The same tests: an event that fails because the store is down still waits
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T05:20:59.210Z - 2026-12-26: next on the branch of 0305-kxc, since both change the same code.

### 2026-12-26T05:58:10.664Z - 2026-12-26: finished on the shared branch; the whole test suite and an independent review run before the pull request.

### 2026-12-26T06:08:43.791Z - 2026-12-26: the whole test suite passed, and a test with over 2,000 killed processes lost no confirmed event. The independent review found defects in the replay around that; they are being corrected on the branch before the pull request.

### 2026-12-26T06:56:24.385Z - 2026-12-26: second review: one rule for session ids is to be shared by the server and the replay, and PROTOCOL.md is to say in both places that an event that can never be stored is dropped.

### 2026-12-26T07:17:10.310Z - 2026-12-26: the server, the replay and the hooks now share one rule for session ids, and PROTOCOL.md says in both places that an event that can never be stored is dropped. The last check is running.

### 2026-12-26T08:00:15.863Z - 2026-12-26: merged (PR 178). A server must have this version to answer 413 for an event that can never be stored; with an older one such an event waits as before.
