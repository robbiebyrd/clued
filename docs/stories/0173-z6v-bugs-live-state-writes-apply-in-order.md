---
id: 0173-z6v
title: A session's live state changes apply in order
purpose: A session never shows an older state than its latest hook event put it in.
type: bugs
status: complete
priority: "2"
created: "2026-12-17T21:47:47.067Z"
updated: "2026-12-17T22:44:02.829Z"
started: "2026-12-17T22:41:22.506Z"
completed: "2026-12-17T22:44:02.829Z"
tags:
  - session
  - capture
  - concurrency
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
---

# A session's live state changes apply in order

## Problem Statement

The daemon runs each hook event's live-state write (`ingest.observeState` → `SetLiveState`) on its own goroutine, and `SetLiveState` is last-writer-wins on both stores (memsession, mongosession): it ignores the event's `at`. Two quick state changes of one session (e.g. PreToolUse → working, then PermissionRequest → waiting) can therefore be applied in either order, so the session can show `working` while it actually waits for permission, and `state_changed` events go out of order, until the next state-bearing event.

**Issue:** session/ingest/ingest.go observeState (detached per event); session/memsession SetLiveState, session/mongosession SetLiveState (ignore `at`).

**Impact:** Dashboards and the VSCode Sessions view show a wrong state; clients reacting to `waiting` (permission prompts) miss it.

## Steps

### 1: Stale writes lose

Make `SetLiveState` conditional in every session store: it applies only when the stored `live_state_at` is older than (or absent, or equal-and-same-state as) the write's `at`, atomically (Mongo: a filter on `live_state_at`; memory: under the lock). A stale write is not an error. Add the rule to `session/sessiontest` so every store (and `remotesession` over `sessionapi`) passes it.

### 2: Ordered per session in the daemon

Serialise each session's state writes in ingest (per-session ordering, not a global lock) so the store sees them in event order where it can; step 1 still guards against what arrives late. Keep the hook path non-blocking.

### 3: Events follow the stored state

`state_changed` (sessionevents) is published only when the write was applied, so a stale write publishes nothing.

## Acceptance Criteria

- [x] A stale `SetLiveState` (older `at`) leaves the newer state in place on memsession, mongosession and remotesession (sessiontest conformance)
- [x] Two state events of one session written concurrently in reverse order end in the later event's state, and only applied writes publish `session.state_changed`
- [x] VERIFY: cd mind-palace && go test -race ./...

## Work Log

### 2026-12-17T22:41:45.821Z - Fixed on fix/0173, merged into feat/open-event-protocol (8ec71f7). SetLiveState is conditional in every store (stale writes change nothing; Mongo orders by an int64 nanosecond key `live_state_seen_ns`, needs MongoDB 4.2+); ingest serialises each session's state writes; state_changed is published only for applied writes. Decision differing from Step 1's wording: equal `at` with a different state applies (later arrival wins), because the daemon now writes in event order. Parked: two relay processes in remote mode can still publish state_changed out of store order (self-heals at the next state event).
