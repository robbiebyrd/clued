---
id: 0203-0ga
title: Callers of deleted symbols in graph/impact and the impact report
purpose: List the callers that still refer to a symbol the branch removed, which are the ones that break.
type: feat
status: in_progress
priority: "3"
created: "2026-12-19T01:15:39.247Z"
updated: "2026-12-19T02:31:18.242Z"
started: "2026-12-19T02:31:18.242Z"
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
  stories:
    - ["0195-usc", "depends"]
    - ["0197-yc9", "depends"]
  plans:
    - ["0029-8t0", "included", ["9.1"]]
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
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Callers of deleted symbols in graph/impact and the impact report

## Problem Statement

A symbol the branch deleted is hidden in the session's view, so `graph/impact` cannot see its callers. Those callers are the most likely breakage: unchanged files that still call something that no longer exists.

**Impact:** The impact report misses the change most likely to break the build or another package.

## Steps

### 1: Failing route tests

On memgraph, with a base layer and a session overlay that removes a symbol, cover three cases. A caller in an unchanged visible file is listed with `Deleted: true`. A caller in a changed file is counted. A renamed file's old path is read in the base view.

### 2: Route

Read each changed file's outline in `codegraph.BaseView()` and in the session view. A base symbol whose kind and qualified name are gone from the session view is a candidate. Read its incoming edges in the base view and keep the callers that are visible and unchanged in the session view. Add `ImpactFile.OldPath` and `ImpactItem.Deleted`.

### 3: DiffRanges removed lines

Write failing tests for the removed lines (at most 500 per file) and a rename's old path, then implement `ctxdata.FileRanges.Removed(name)` as a whole-word match.

### 4: Filter and template

In the `impact` source, drop candidates whose name is not in the removed lines (symbols the default branch added after the merge base). The template marks the rest `deleted`; add a golden for it. Update PROTOCOL.md.

### 5: Run

Run `go test -race ./server/codeapi/ ./collect/...`, and the FalkorDB run when `MIND_PALACE_TEST_FALKORDB_URL` is set.

## Acceptance Criteria

- [ ] VERIFY: `graph/impact` returns deleted symbols with their callers in unchanged visible files, marked `Deleted`, and counts callers in changed files
- [ ] VERIFY: A symbol the default branch added after the merge base is not reported as deleted
- [ ] VERIFY: A renamed file's removed symbols are found under its old path
- [ ] VERIFY: The `impact` template marks deleted symbols, with a golden
- [ ] VERIFY: `go test -race ./...` passes, and the FalkorDB run when its URL is set

## Files

- `mind-palace/server/codeapi/impact.go` - deleted symbols
- `mind-palace/server/codeapi/impact_test.go` - tests
- `mind-palace/collect/gitprobe/gitprobe.go` - removed lines and old path
- `mind-palace/collect/ctxdata/ctxdata.go` - FileRanges.Removed
- `mind-palace/collect/ctxsource/impact.go` - filter
- `mind-palace/collect/ctxtmpl/builtin/impact.tmpl` - deleted mark
- `PROTOCOL.md` - route fields

## Work Log
