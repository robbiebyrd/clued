---
id: 0143-mb7
title: Keep the context cache warm in the local daemon
purpose: Renders are fast in local mode, between events too.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-15T19:16:40.496Z"
updated: "2026-12-16T16:45:41.793Z"
started: "2026-12-16T16:19:12.874Z"
completed: "2026-12-16T16:45:41.793Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 14
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/session/daemon/daemon.go
      - mind-palace/cli/session.go
      - mind-palace/session/daemon/daemon_test.go
  stories:
    - ["0142-j72", "depends"]
  plans:
    - ["0014-tqk", "included", ["6.2"]]
    - ["0013-r1f", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
---

# Keep the context cache warm in the local daemon

## Problem Statement

The local daemon sees every event but SessionStart and has timers, so it can refresh on events and once a minute while a session is live.

This is section 6.2 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

An event answers before a blocked `Warm` returns. One warm per root is in flight at a time. The timer warms roots that had an event in the last 30 min, and none later or after `SessionEnd`. Shutdown cancels a running warm. A nil `Warm` changes nothing.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./session/daemon/ -run Warm`

### 3: Implement

New options `Warm func(ctx context.Context, root string)` and `WarmInterval time.Duration` (default 60 s); the daemon does not import `collect`. `cli/session.go` supplies the function over `primeCollector`. Run it through `d.background`.

### 4: Run the tests and see them pass

`go test -race ./session/daemon/ ./cli/`

### 5: Commit

`git commit -s -m "daemon: keep the context cache warm"`

## Acceptance Criteria

- [x] An event is answered before the refresh finishes
- [x] At most one refresh per project runs at a time
- [x] The timer stops for a project 30 min after its last event, and at `SessionEnd`
- [x] VERIFY: `cd mind-palace && go test -race ./session/daemon/ ./cli/`

## Files

- `mind-palace/session/daemon/daemon.go` - changed
- `mind-palace/cli/session.go` - changed
- `mind-palace/session/daemon/daemon_test.go` - tests

## Work Log
