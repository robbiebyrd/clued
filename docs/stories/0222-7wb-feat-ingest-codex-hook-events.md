---
id: 0222-7wb
title: Ingest Codex hook events
purpose: Codex hook events create Codex sessions and are stored translated.
type: feat
status: blocked
priority: "3"
created: "2026-12-21T14:50:51.069Z"
updated: "2026-12-22T17:51:53.239Z"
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
    - ["0033-tlp", "included", ["5.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Ingest Codex hook events

## Problem Statement

`session/ingest` treats every event as Claude Code's.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 5.2, including a golden that Claude Code events are unchanged.

### 2: Implement

`clued_agent`, `codex.Event`, `ProjectPath` from cwd.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/ingest`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:52.776Z - Blocked (2026-12-22): design 0036-how replaces this story's approach (Codex events become an adapter of the agent-neutral hook library, not a translation into Claude Code's shape). The capture half is carried by plan 0037-krm and the rest by plan 0038-vw4; do not start it from plan 0033.
