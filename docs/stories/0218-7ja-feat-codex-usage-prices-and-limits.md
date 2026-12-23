---
id: 0218-7ja
title: Codex usage, prices and limits
purpose: Codex tokens, cost and rate limits show up in clued's usage, budget and limits tools.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:44.594Z"
updated: "2026-12-23T17:19:49.351Z"
started: "2026-12-23T15:56:55.203Z"
completed: "2026-12-23T17:19:49.351Z"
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
  web:
    Pull request: https://github.com/robbiebyrd/clued/pull/135
  stories:
    - ["0294-a8a", "depends"]
  plans:
    - ["0033-tlp", "included", ["4.2"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex usage, prices and limits

## Problem Statement

Codex writes the tokens of each model request as a `token_usage_record` and its rate limits as `token_count` records in the rollout. clued's usage, cost and budget were made for Claude Code's `message.usage`.

Prices and the mapping of rate limits are done. What is open is the proof that usage, cost and budget are right for a Codex session. The usage enricher itself is moved to the neutral record by 0294-a8a.

## Steps

### 1: Prices and limits

Done in PR #123: list prices of 12 OpenAI models and the current Claude models, with source and date, and `codex.LimitsInput` for a `token_count` record.

### 2: Usage of a Codex session

Section 4.2 of plan 0033-tlp. Store the lines of each recorded rollout, run the usage enricher and ask the usage query. Usage is stored per request, never per turn: a sum over several requests could be charged the long-prompt price. Cached and cache-write tokens are subtracted, because OpenAI's `input_tokens` includes both. A record of another thread is skipped.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session ./session/agents/codex`: prices, and rate limits from a `token_count` record
- [x] VERIFY: `cd mind-palace && go test -race ./session/query`: a priced Codex model has a cost, summed request by request; an unknown model has tokens and no cost
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`
- [x] VERIFY: `cd mind-palace && go test -race ./session/enrichers ./session/query`: the usage of every recorded thread equals Codex's own total, minus the parent's for a fork, also when the fork holds a copy of its parent's records; a subagent's file is compared as a thread of its own

## Work Log

### 2026-12-22T17:51:55.142Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.

### 2026-12-23T09:51:10.748Z - Partly unblocked (2026-12-23): prices and the mapping of Codex rate limits do not depend on design 0041-he5 and start now. Usage still waits for the approval, the Codex adapter (0217-mo2) and the moved enrichers.

### 2026-12-23T10:40:27.636Z - Prices and limits built (2026-12-23): 12 OpenAI models and the current Claude models from the vendors' pricing pages, and codex.LimitsInput for a token_count record. Review found no defects. For the usage half: store usage per request, not per turn, because a sum over requests could be charged the long-prompt price; and subtract cached and cache-write tokens, because OpenAI's input_tokens includes both.

### 2026-12-23T10:43:44.100Z - Prices and limits merged to main in PR #123. The usage half stays open.

### 2026-12-23T14:30:38.011Z - Rewritten (2026-12-23) as approved design 0041-he5 says. Prices and limits are done (PR #123); only usage is open. Blocked: it waits only on 0294-a8a, whose usage enricher reads the neutral record. The Codex adapter it also needs is on main (0217-mo2, PR #125). Calling LimitsInput at capture moved to 0223-pzk, because capture is what sees the token_count lines.

### 2026-12-23T15:56:55.849Z - Unblocked and started 2026-12-23: 0294-a8a is merged (PR #131), so the usage enricher reads the neutral record.

### 2026-12-23T17:15:12.803Z - 2026-12-23: tests only, in https://github.com/robbiebyrd/clued/pull/135. The usage of every recorded thread equals Codex's own total. A subagent's file is compared as a thread of its own, because no query reads the usage of subagents yet, for Claude Code either. A rounding difference of 0.0001 USD in groups with several models is story 0302-uoj.

### 2026-12-23T17:19:46.459Z - Merged in PR #135 (2026-12-23). The criterion on recorded rollouts now names threads: no query reads the usage of subagents yet, for Claude Code either (design 0041-he5 defers it). The full race suite passes, also on MongoDB.
