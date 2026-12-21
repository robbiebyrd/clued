---
id: 0230-5y5
title: Prime Codex sessions
purpose: Codex sessions start with clued's context report.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:57.979Z"
updated: "2026-12-21T14:50:57.979Z"
tags:
  - codex
  - prime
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
    - ["0032-z7t", "included", ["7.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Prime Codex sessions

## Problem Statement

`hook prime` answers only Claude Code, and Codex caps injected context at `additionalContextLimit` (2500 tokens by default).

## Steps

### 1: Failing tests

Per plan 0032-z7t section 7.1.

### 2: Size the limit

Measure the report and set `additionalContextLimit` in `hooks/codex-hooks.json`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./cli`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log
