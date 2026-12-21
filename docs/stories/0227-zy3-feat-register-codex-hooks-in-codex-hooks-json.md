---
id: 0227-zy3
title: Register Codex hooks in ~/.codex/hooks.json
purpose: Setup installs and removes clued's Codex hooks without touching anything else.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:55.156Z"
updated: "2026-12-21T14:50:55.156Z"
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
    - ["0032-z7t", "included", ["6.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Register Codex hooks in ~/.codex/hooks.json

## Problem Statement

Codex hooks must live in `~/.codex/hooks.json` with commands that never change between releases, written safely and removed cleanly.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 6.2.

### 2: Implement

`hooks/codex-hooks.json`, `register-hooks --codex` / `--codex-off`, uninstall.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log
