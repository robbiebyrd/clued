---
id: 0219-dul
title: Codex hook payload translator and patch parser
purpose: Codex hook events are stored in the shape clued's hook readers use.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:46.420Z"
updated: "2026-12-23T03:12:00.264Z"
started: "2026-12-23T03:11:51.973Z"
completed: "2026-12-23T03:12:00.264Z"
tags:
  - codex
  - capture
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
    - docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md
    - docs/plans/0032-z7t-impl-implement-clued-for-codex-and-other-agents.md
  plans:
    - ["0033-tlp", "included", ["4.3"]]
    - ["0037-krm", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Codex hook payload translator and patch parser

## Problem Statement

Command search, file history, code sync, live state and peers read hook events by Claude Code tool name; Codex's shell and `apply_patch` events match none of them.

## Steps

### 1: Failing tests

Goldens per payload, shell to `Bash`, two-file patch to two `Edit` events, `PatchFiles` cases.

### 2: Implement

`codex.Event`, `codex.PatchFiles`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/agents/codex`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:45.206Z - Blocked (2026-12-22): design 0036-how replaces this story's approach (Codex events become an adapter of the agent-neutral hook library, not a translation into Claude Code's shape). Plan 0037-krm (in progress) carries it; do not start it from plan 0033. 0037-krm step 6.2 relinks it.

### 2026-12-22T19:21:12.282Z - Carried out by plan 1 of design 0036-how (0037-krm)

### 2026-12-23T03:11:43.820Z - Done by plan 0037-krm (v1.2.49, #97): the Codex adapter mind-palace/agenthook/codex with its patch parser (story 0240-vkv) replaces the translator into Claude Code's shape; go test ./session/agents/codex and the full suite pass on main (CI at 0d3117d and 821c298). Closed as carried out by the agent-neutral design, not as first scoped.
