---
id: 0305-kxc
title: Two hooks at the same time lose no waiting hook event
purpose: An event that one process adds to events.wal while another replays the file is deleted without being stored.
type: bugs
status: in_progress
priority: "2"
created: "2026-12-24T01:55:30.938Z"
updated: "2026-12-26T06:56:22.882Z"
started: "2026-12-26T05:20:51.464Z"
tags:
  - capture
  - hooks
  - remote
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: in_progress
  "2":
    status: pending
  "3":
    status: pending
---

# Two hooks at the same time lose no waiting hook event

## Problem Statement

An event that cannot be stored waits in `events.wal`. `wal.Flush` (`session/wal/wal.go`) reads the file, stores the events and then truncates and rewrites it. Only a mutex inside one process keeps `Append` away meanwhile. In remote mode every hook is its own process and both appends and replays, and `hooks/event-relay` appends too. Seen in a test with two services on one file: the second appends while the first waits for its insert, both report success, and the second event is neither stored nor in the file. Two replays at once can also store an event twice. A process that ends during the rewrite can lose what was left.

## Steps

### 1: Test first

Two services with the same file: one appends while the other's insert waits. The appended event must be stored or still be in the file. A second test with two replays at once stores each event once.

### 2: One replay at a time, and no rewrite in place

Take a file lock for replay and append across processes, as the daemon's socket and the relay's catch-up do, or move the file aside before it is replayed. A replay that does not get the lock leaves the file to the one that has it. `hooks/event-relay` has no lock, so its append must stay safe too. What is kept is written to a new file and renamed.

### 3: PROTOCOL.md

Say who may write the file, and how.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/wal ./session/ingest`: an event added while another process replays the file is stored or still in the file
- [ ] VERIFY: `cd mind-palace && go test -race ./session/wal ./session/ingest`: two replays at once store each event once
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T05:20:52.846Z - 2026-12-26: started, on a branch of its own.

### 2026-12-26T05:58:09.412Z - 2026-12-26: finished on the shared branch; the whole test suite and an independent review run before the pull request.

### 2026-12-26T06:08:41.659Z - 2026-12-26: the whole test suite passed, and a test with over 2,000 killed processes lost no confirmed event. The independent review found defects in the replay around that; they are being corrected on the branch before the pull request.

### 2026-12-26T06:56:22.882Z - 2026-12-26: a second independent review of the corrections confirmed smaller findings on the branch, none of which loses a stored event. They are being corrected, each with a test, before the pull request.
