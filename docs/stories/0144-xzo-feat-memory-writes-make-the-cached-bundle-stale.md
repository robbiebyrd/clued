---
id: 0144-xzo
title: Memory writes make the cached bundle stale
purpose: A note just written is in the next render.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-15T19:16:42.290Z"
updated: "2026-12-16T16:56:14.780Z"
started: "2026-12-16T16:45:43.685Z"
completed: "2026-12-16T16:56:14.780Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 15
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/cli/memory.go
      - mind-palace/session/sessionmcp/sessionmcp.go
      - mind-palace/cli/memory_test.go
      - mind-palace/session/sessionmcp/sessionmcp_test.go
  stories:
    - ["0134-qal", "depends"]
    - ["0138-7jj", "depends"]
    - ["0133-i1r", "depends"]
  plans:
    - ["0014-tqk", "included", ["6.3"]]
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

# Memory writes make the cached bundle stale

## Problem Statement

The memory bundle may be up to 5 min old in the cache, so a `remember` or a forget could go unseen.

This is section 6.3 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

After `remember`, `forget_memory` (not its dry run) and `session memory run`, the next render of `.Memory` shows the change although the entry is under 5 min old.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./cli/ ./session/sessionmcp/ -run Memory`

### 3: Implement

Call `ctxcache.Touch(configDir, "memory")` after each successful write.

### 4: Run the tests and see them pass

`go test -race ./cli/ ./session/sessionmcp/`

### 5: Commit

`git commit -s -m "memory: a write makes the cached bundle stale"`

## Acceptance Criteria

- [x] After `remember`, `forget_memory` and `session memory run`, the next render shows the change at once
- [x] A dry run of `forget_memory` changes nothing
- [x] VERIFY: `cd mind-palace && go test -race ./cli/ ./session/sessionmcp/`

## Files

- `mind-palace/cli/memory.go` - changed
- `mind-palace/session/sessionmcp/sessionmcp.go` - changed
- `mind-palace/cli/memory_test.go` - tests
- `mind-palace/session/sessionmcp/sessionmcp_test.go` - tests

## Work Log
