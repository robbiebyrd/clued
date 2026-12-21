---
id: 0226-8wq
title: Codex launcher and data folder
purpose: Codex hooks run the current clued release from a stable command and never write into Codex's own plugin folder.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:54.602Z"
updated: "2026-12-21T14:50:54.602Z"
tags:
  - codex
  - hooks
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
    - ["0032-z7t", "included", ["6.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex launcher and data folder

## Problem Statement

The launcher reads only Claude Code's `plugin-root`, and the hooks honour `CLAUDE_PLUGIN_DATA`, which Codex sets to its own folder.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 6.1.

### 2: Implement

`--agent codex`, `plugin-root-codex`, data folder fixed for Codex.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log
