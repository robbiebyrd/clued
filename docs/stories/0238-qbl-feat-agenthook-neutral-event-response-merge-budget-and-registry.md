---
id: 0238-qbl
title: 'agenthook: neutral event, response, merge, budget and registry'
purpose: Give clued one agent-neutral hook event and response that every listener is written against.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:27.437Z"
updated: "2026-12-22T17:00:31.608Z"
started: "2026-12-22T17:00:25.739Z"
completed: "2026-12-22T17:00:31.608Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-1
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 2
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  plans:
    - ["0037-krm", "included", ["2.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# agenthook: neutral event, response, merge, budget and registry

## Problem Statement

Each hook subcommand decodes Claude Code's payload and prints Claude Code's output itself. There is no shared event type, no rule for combining two hooks' answers, and no list of listeners.

The full task, with interfaces, test names and exact values, is section 2.1 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

The merge, lowering, `Cut`, budget and registry tests of plan 0037-krm section 2.1 Step 1, including `TestCutMarksAndKeepsRunes` (a cut never splits a multi-byte character).

### 2: Types

`Event`, `Session`, `Subagent`, `Tool`, `MCPCall`, `FileOp`, `Hunk`, `Kind`, `ToolKind`, `FileOpKind`, `Response`, `Permission`, `Answer`, `Capabilities`, `Listener`, `Mode`, `Registry` and the `Adapter` interface, with the exact fields the plan's Interfaces block lists.

### 3: `Merge`, `Lower`, `Cut`, the context budget, `Registry.Add` and `Select`

Strictest permission wins (deny > ask > allow > none), contexts joined in order, halt sticky, keep-going wins, ties to the earlier listener.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./agenthook/`
- [x] [MANUAL] Package `agenthook` imports only the standard library

## Work Log

### 2026-12-22T17:00:29.175Z - Implemented on branch agent-hooks (3ca8d5d, merged 81dc7d0); review approved. go test ./agenthook/ passes; package imports only the standard library.
