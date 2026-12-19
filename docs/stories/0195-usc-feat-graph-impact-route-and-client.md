---
id: 0195-usc
title: graph/impact route and client
purpose: Answer in one server call which symbols a set of changed line ranges touches and who calls them from outside those files.
type: feat
status: pending
priority: "3"
created: "2026-12-19T01:07:35.786Z"
updated: "2026-12-19T01:07:35.786Z"
tags:
  - code-graph
  - impact
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  specs:
    - docs/plans/0028-yf9-dsgn-peers-budget-and-impact-context-reports.md
  plans:
    - ["0029-8t0", "included", ["3.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# graph/impact route and client

## Problem Statement

The code graph routes answer for one symbol, file or package at a time. To find a branch's changed symbols and their callers today takes an outline per file plus a neighbors call per symbol: 20 to 40 round trips over a clued server.

**Impact:** The `impact` report would be too slow to render, and an agent doing it by hand spends many tool calls.

## Steps

### 1: Failing route tests on memgraph

Write the cases from plan 0029-8t0 section 3.1, step 1: nested symbols, callers inside and outside the changed files, unindexed paths, the caps and their 400s, the token cap with a cursor, and another account's session.

### 2: Implement POST graph/impact

Implement `codeapi.ImpactBody`, `ImpactItem` and the handler, reusing `neighbors`' view resolution, token accounting and cursor (tool `graph.impact`). The default relations are callers, references and implementations.

### 3: remotecode client

Add `(*remotecode.Store).Impact` with an httptest round trip; `ErrUnknownSession` is mapped as for the other routes.

### 4: PROTOCOL.md and runs

Add the route to PROTOCOL.md. Run `go test -race ./server/codeapi/ ./code/remotecode/`, and the FalkorDB run when `MIND_PALACE_TEST_FALKORDB_URL` is set.

## Acceptance Criteria

- [ ] VERIFY: `POST …/code/graph/impact` returns the innermost changed symbols with callers outside the changed files, `InChanged` counts and `Unindexed` paths
- [ ] VERIFY: It answers 400 for more than 100 files, more than 50 ranges in a file, a bad range and an unknown relation; it refuses another account's session like `neighbors`
- [ ] VERIFY: A token-capped answer continues with its cursor
- [ ] VERIFY: `remotecode.Store.Impact` round-trips over httptest
- [ ] VERIFY: PROTOCOL.md lists the route; the FalkorDB run passes when its URL is set

## Files

- `mind-palace/server/codeapi/impact.go` - new: route
- `mind-palace/server/codeapi/impact_test.go` - new
- `mind-palace/server/codeapi/graph.go` - register the route
- `mind-palace/code/remotecode/graph.go` - Store.Impact
- `PROTOCOL.md` - route

## Work Log
