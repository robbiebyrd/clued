---
id: 0307-fj0
title: A hook event stored late gets its account and its session
purpose: Events that hooks/event-relay put into events.wal are stored without account_id, and their session may have no record.
type: bugs
status: complete
priority: "3"
created: "2026-12-24T01:55:38.887Z"
updated: "2026-12-26T08:00:16.218Z"
started: "2026-12-26T05:58:08.156Z"
completed: "2026-12-26T08:00:14.555Z"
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
  "4":
    status: complete
---

# A hook event stored late gets its account and its session

## Problem Statement

`ingest.Service.Handle` stamps an event with the account, the host and the time, and stores the session. When the daemon cannot be reached, `hooks/event-relay` writes the event to `events.wal` as it came. `FlushWAL` adds only a time, and that is the time of the replay. Seen with MongoDB: the replayed event has no `account_id`, and `GetSession` for its session answers not found. Queries limited to an account do not see such an event. A clued server adds the account itself, so this concerns local mode.

## Steps

### 1: Test first

An event as `hooks/event-relay` writes it, replayed into an empty store: it has the account and the host, and its session exists.

### 2: Replay an event as if it had just come

What an event lacks is added at the replay as `Handle` does. An event that `Handle` stamped before it was buffered keeps its values. An old event must not set the session's live state over a newer one.

### 3: The time of the event

`hooks/event-relay` writes no time. Let it add one, if that can be done without a new process per event; otherwise say in PROTOCOL.md that the time is that of the replay.

### 4: Events already stored

Decide whether events without an account are given one by an existing migration, and write down which.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/ingest`: a replayed event has the account and the host, its session exists, and a newer live state stays
- [x] VERIFY: `cd mind-palace && go test ./plugin/`: an event that `hooks/event-relay` buffered while the daemon was down is found by a query for the account once the daemon runs
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T05:20:59.633Z - 2026-12-26: follows 0306-1w7 on the branch of 0305-kxc.

### 2026-12-26T05:58:11.146Z - 2026-12-26: finished on the shared branch; the whole test suite and an independent review run before the pull request.

### 2026-12-26T06:08:44.333Z - 2026-12-26: the whole test suite passed, and a test with over 2,000 killed processes lost no confirmed event. The independent review found defects in the replay around that; they are being corrected on the branch before the pull request.

### 2026-12-26T06:56:24.941Z - 2026-12-26: second review: for a session without a model the newest waiting model is to win, and last_seen is to be written during the replay instead of at its end. Being corrected.

### 2026-12-26T07:17:10.934Z - 2026-12-26: the newest waiting model wins, the replay's first record of a session never replaces one that is there, and last_seen is written during the replay. The last check is running.

### 2026-12-26T08:00:16.218Z - 2026-12-26: merged (PR 178). Events stored earlier without an account stay as they are, because nothing says whose they were.
