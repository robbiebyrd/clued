---
id: 0224-mcw
title: Remote relay and catch-up for Codex
purpose: Codex sessions reach a clued server in remote mode, and an old server is refused.
type: feat
status: blocked
priority: "3"
created: "2026-12-21T14:50:52.384Z"
updated: "2026-12-22T17:51:59.615Z"
tags:
  - codex
  - remote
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
    - ["0033-tlp", "included", ["5.4"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Remote relay and catch-up for Codex

## Problem Statement

`hook relay` and `session/catchup` accept only Claude Code transcripts and know nothing of server capabilities.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 5.4.

### 2: Implement

Codex root, translated push, newer-rollout catch-up, refusal on missing capability.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/catchup ./cli ./plugin`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:58.341Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.
