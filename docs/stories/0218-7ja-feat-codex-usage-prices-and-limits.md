---
id: 0218-7ja
title: Codex usage, prices and limits
purpose: Codex tokens, cost and rate limits show up in clued's usage, budget and limits tools.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:44.594Z"
updated: "2026-12-21T14:50:44.594Z"
tags:
  - codex
  - usage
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
    - ["0032-z7t", "included", ["4.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex usage, prices and limits

## Problem Statement

Codex reports cumulative token counts and rate-limit snapshots in the rollout; clued counts per-message `usage` and status-line limit samples.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 4.2.

### 2: Implement

Turn deltas on the closing assistant line; `LimitsInput`; OpenAI list prices fetched (source and date in a comment).

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/...`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log
