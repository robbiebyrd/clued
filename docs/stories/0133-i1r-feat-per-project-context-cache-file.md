---
id: 0133-i1r
title: Per-project context cache file
purpose: Collected context is kept between processes, privately and without corruption.
type: feat
status: in_progress
priority: "3"
effort: M
created: "2026-12-15T19:16:29.727Z"
updated: "2026-12-15T19:55:08.497Z"
started: "2026-12-15T19:55:08.497Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 4
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/ctxcache/ctxcache.go
      - mind-palace/collect/ctxcache/ctxcache_test.go
  plans:
    - ["0014-tqk", "included", ["1.4"]]
    - ["0013-r1f", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
---

# Per-project context cache file

## Problem Statement

Remote mode has no resident process, so what a background run collected must be on disk for the next render, with several sessions writing at once.

This is section 1.4 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

`TestRoundTrip`; `TestModes` (file 0600, directory 0700); `TestUnreadableIsEmpty` (missing, truncated JSON and another `Schema` each load as empty, without error); `TestConcurrentUpdates` (20 goroutines each add one entry with retry on `ErrLocked`: the file always parses and holds all 20); `TestStaleLockIsTaken` (a lock file older than 60 s does not block); `TestSymlinkedRootSharesTheFile`.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/ctxcache/`

### 3: Implement

`PathFor` is `<dir>/context/<first 16 hex of sha256(EvalSymlinks(abs root))>.json`. Follow `session/catchup/state.go` for the exclusive lock file and the temp file plus rename. `Update` loads under the lock, so it never drops another writer's entry. `Touch` writes `<dir>/context/<source>.stamp`; `StampSum` hashes its mtime (empty when missing).

### 4: Run the tests and see them pass

`go test -race ./collect/ctxcache/`

### 5: Commit

`git commit -s -m "context: per-project cache file"`

## Acceptance Criteria

- [ ] Concurrent writers lose no entry and never leave an unreadable file
- [ ] The file is 0600 in a 0700 directory
- [ ] A missing, corrupt or other-version file loads as empty
- [ ] VERIFY: `cd mind-palace && go test -race ./collect/ctxcache/`

## Files

- `mind-palace/collect/ctxcache/ctxcache.go` - new
- `mind-palace/collect/ctxcache/ctxcache_test.go` - tests

## Work Log
