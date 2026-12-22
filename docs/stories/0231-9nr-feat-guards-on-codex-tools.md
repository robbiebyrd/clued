---
id: 0231-9nr
title: Guards on Codex tools
purpose: write-guard, peer-guard and stop-guard protect Codex sessions as they do Claude Code's.
type: feat
status: blocked
priority: "3"
created: "2026-12-21T14:50:58.661Z"
updated: "2026-12-22T19:21:20.638Z"
tags:
  - codex
  - guards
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
    - ["0033-tlp", "included", ["7.2"]]
    - ["0037-krm", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Guards on Codex tools

## Problem Statement

`hookguard` matches only Claude Code tool names, so Codex's `apply_patch` and shell calls pass unguarded.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 7.2.

### 2: Implement

Reuse `codex.PatchFiles`, validate paths inline.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./hookguard ./cli`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:51.079Z - Blocked (2026-12-22): design 0036-how replaces this story's approach (Codex events become an adapter of the agent-neutral hook library, not a translation into Claude Code's shape). Plan 0037-krm (in progress) carries it; do not start it from plan 0033. 0037-krm step 6.2 relinks it.

### 2026-12-22T19:21:20.637Z - Carried out by plan 1 of design 0036-how (0037-krm)
