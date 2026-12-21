---
id: 0231-9nr
title: Guards on Codex tools
purpose: write-guard, peer-guard and stop-guard protect Codex sessions as they do Claude Code's.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:58.661Z"
updated: "2026-12-21T14:50:58.661Z"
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
    - ["0032-z7t", "included", ["7.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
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
