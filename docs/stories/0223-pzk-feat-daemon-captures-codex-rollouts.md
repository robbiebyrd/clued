---
id: 0223-pzk
title: Daemon captures Codex rollouts
purpose: The local daemon tails Codex rollouts, keeps transcripts even if hooks are skipped, and reports skipped hooks.
type: feat
status: blocked
priority: "3"
created: "2026-12-21T14:50:51.636Z"
updated: "2026-12-22T17:51:57.099Z"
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
    - ["0033-tlp", "included", ["5.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Daemon captures Codex rollouts

## Problem Statement

The daemon tails only under `~/.claude/projects`; a Codex hook skipped after a change would lose the session silently.

## Steps

### 1: Failing tests

Cases (a)-(f) of plan 0032-z7t section 5.3.

### 2: Implement

Codex root, per-line transform, `watchCodexRoot`, missing-hooks state on `/health` and `session status`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/daemon`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:55.866Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.
