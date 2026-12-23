---
id: 0218-7ja
title: Codex usage, prices and limits
purpose: Codex tokens, cost and rate limits show up in clued's usage, budget and limits tools.
type: feat
status: in_progress
priority: "3"
created: "2026-12-21T14:50:44.594Z"
updated: "2026-12-23T10:43:44.100Z"
started: "2026-12-23T09:51:14.889Z"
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
    - ["0033-tlp", "included", ["4.2"]]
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

### 2026-12-22T17:51:55.142Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.

### 2026-12-23T09:51:10.748Z - Partly unblocked (2026-12-23): prices and the mapping of Codex rate limits do not depend on design 0041-he5 and start now. Usage still waits for the approval, the Codex adapter (0217-mo2) and the moved enrichers.

### 2026-12-23T10:40:27.636Z - Prices and limits built (2026-12-23): 12 OpenAI models and the current Claude models from the vendors' pricing pages, and codex.LimitsInput for a token_count record. Review found no defects. For the usage half: store usage per request, not per turn, because a sum over requests could be charged the long-prompt price; and subtract cached and cache-write tokens, because OpenAI's input_tokens includes both.

### 2026-12-23T10:43:44.100Z - Prices and limits merged to main in PR #123. The usage half stays open.
