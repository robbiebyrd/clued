---
id: 0195-usc
title: graph/impact route and client
purpose: Answer in one server call which symbols a set of changed line ranges touches and who calls them from outside those files.
type: feat
status: complete
priority: "3"
created: "2026-12-19T01:07:35.786Z"
updated: "2026-12-19T02:09:38.597Z"
started: "2026-12-19T01:44:57.461Z"
completed: "2026-12-19T02:09:38.597Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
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

- [x] VERIFY: `POST …/code/graph/impact` returns the innermost changed symbols with callers outside the changed files, `InChanged` counts and `Unindexed` paths
- [x] VERIFY: It answers 400 for more than 100 files, more than 50 ranges in a file, a bad range and an unknown relation; it refuses another account's session like `neighbors`
- [x] VERIFY: A token-capped answer continues with its cursor
- [x] VERIFY: `remotecode.Store.Impact` round-trips over httptest
- [x] VERIFY: PROTOCOL.md lists the route; the FalkorDB run passes when its URL is set

## Files

- `mind-palace/server/codeapi/impact.go` - new: route
- `mind-palace/server/codeapi/impact_test.go` - new
- `mind-palace/server/codeapi/graph.go` - register the route
- `mind-palace/code/remotecode/graph.go` - Store.Impact
- `PROTOCOL.md` - route

## Work Log

### 2026-12-19T02:09:11.057Z - Done in f5dde5c plus 1eaaafc, merged at e3661bb. A symbol is changed when a range meets its own lines (its span less its children's). codeapi.ImpactResult.Items is []any for fitList; the typed form is remotecode.ImpactResult. remotecode/graph_test.go is new. Follow-up 1eaaafc, after a security review flagged the unbounded work: at most 200 changed symbols (exported first), reading stops after 20,000 edges per request (truncated, no cursor), and the 50-range cap holds for a path named twice. PROTOCOL.md 7.14 documents it. Not run here: FalkorDB (no server on 6379).
