---
id: 0219-dul
title: Codex hook payload translator and patch parser
purpose: Codex hook events are stored in the shape clued's hook readers use.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:46.420Z"
updated: "2026-12-21T14:50:46.420Z"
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
    - ["0032-z7t", "included", ["4.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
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

- [ ] VERIFY: `cd mind-palace && go test ./session/agents/codex`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log
