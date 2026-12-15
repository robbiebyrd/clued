---
id: 0130-9ob
title: Typed data model for collected context
purpose: Templates need values to pick from, not finished text.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-15T19:16:20.012Z"
updated: "2026-12-15T19:25:00.525Z"
started: "2026-12-15T19:21:47.119Z"
completed: "2026-12-15T19:25:00.525Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 1
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/ctxdata/ctxdata.go
      - mind-palace/collect/prime/ports.go
      - mind-palace/collect/ctxdata/ctxdata_test.go
  plans:
    - ["0014-tqk", "included", ["1.1"]]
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

# Typed data model for collected context

## Problem Statement

The prime report's sections return finished strings, so a commit, a plan or a memory note cannot be used on its own. Every later story reads or fills these types.

This is section 1.1 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing test

`TestMetaIsReachableFromEveryValue`: for each type below, set `v.Info().State = Fresh` and read it back through the embedded field; marshal to JSON and back and compare with `reflect.DeepEqual`.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/ctxdata/`

### 3: Implement the types

Exactly the types under Produces. `SessionSnapshot`, `MemoryNote` and `DocSummary` move here from `collect/prime/ports.go` unchanged, and `prime` keeps them as type aliases (`type DocSummary = ctxdata.DocSummary`), so `docsource`, `sessionsource` and their tests compile unchanged.

### 4: Run the tests and see them pass

`go test ./collect/... ./session/sessionmcp/`

### 5: Commit

`git commit -s -m "context: typed data model for collected context"`

## Acceptance Criteria

- [x] Every source has a type carrying `State`, `Error`, `Sentinel` and `CollectedAt`, and survives a JSON round trip
- [x] `docsource`, `sessionsource` and their tests compile unchanged through the aliases in `prime`
- [x] VERIFY: `cd mind-palace && go test ./collect/... ./session/sessionmcp/`

## Files

- `mind-palace/collect/ctxdata/ctxdata.go` - new
- `mind-palace/collect/prime/ports.go` - changed
- `mind-palace/collect/ctxdata/ctxdata_test.go` - tests

## Work Log
