---
id: 0200-9ix
title: code_impact MCP tool
purpose: Let an agent ask in one tool call which symbols its changes touch and who calls them from elsewhere.
type: feat
status: complete
priority: "3"
created: "2026-12-19T01:15:36.263Z"
updated: "2026-12-19T03:04:50.705Z"
started: "2026-12-19T02:47:44.656Z"
completed: "2026-12-19T03:04:50.705Z"
tags:
  - code-graph
  - impact
  - mcp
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
    - ["0203-0ga", "depends"]
  plans:
    - ["0029-8t0", "included", ["6.1"]]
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

# code_impact MCP tool

## Problem Statement

The `impact` report is rendered on demand as text. An agent in the middle of a change would rather call a tool that takes its working directory's diff and returns the changed symbols with their outside callers, in the shape of the other `code_*` tools, with a cursor for long answers.

## Steps

### 1: Failing tool tests

With a fake `CodeGraph`, cover: listed only with the other code tools; posts the working directory's ranges with the tool's view; an unknown session retries with the ref; `paths` limits the files; token cap with a cursor.

### 2: Implement code_impact

Register it in `addCodeTools`. Run `gitprobe.DiffRanges` against `base` (default: the `changes` source's base), apply the removed-lines filter to deleted items, and shape the result with `codeEdge` and `codeLine`.

### 3: Docs

Add the tool to PROTOCOL.md's MCP tools and to `docs/code-graph.md`.

### 4: Run

`go test -race ./session/sessionmcp/` and the full suite.

## Acceptance Criteria

- [x] VERIFY: `code_impact` is listed only where the other code tools are
- [x] VERIFY: It returns the working directory's changed symbols with their outside callers, retries an unknown session with the ref, honours `paths`, and continues a capped answer with its cursor
- [x] [MANUAL] PROTOCOL.md and `docs/code-graph.md` describe it
- [~] [MANUAL] A real call on this repository against Clued Cloud returns the branch's changed symbols
- [x] VERIFY: `go test -race ./...` passes

## Files

- `mind-palace/session/sessionmcp/code_tools.go` - code_impact
- `mind-palace/session/sessionmcp/code_tools_test.go` - tests
- `PROTOCOL.md` - tool
- `docs/code-graph.md` - tool

## Work Log

### 2026-12-19T03:04:35.249Z - Done in 52737ed, merged into feat/peers-budget-impact. code_impact takes base (default: the changes source's base), paths, relations, ref, max_tokens and cursor. It returns symbols with up to 5 callers each, plus inChanged, more, deleted, unindexed and truncated/next. Shared with the impact source through ctxsource.DiffBase, NewImpactChange and ImpactChange.Keep. gitprobe.DiffRanges takes optional paths (--literal-pathspecs), so paths apply before the 100-file cap. With no repository, base or change, the answer is empty and makes no graph call. Criterion 4 (a real call on Clued Cloud) is moved to 0198-42x. Open: eval/codesearch's tool lists do not include code_impact.
