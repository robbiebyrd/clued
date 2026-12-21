---
id: 0216-26u
title: Agent in session tools and CLI
purpose: Users and agents can ask for one agent's sessions and see the agent on each.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:41.265Z"
updated: "2026-12-21T15:53:33.185Z"
started: "2026-12-21T15:50:46.407Z"
completed: "2026-12-21T15:53:33.185Z"
tags:
  - sessions
  - agents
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
    - ["0032-z7t", "included", ["3.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Agent in session tools and CLI

## Problem Statement

`find_sessions`, `get_session_context`, the peers report and `session find` neither filter on nor show the agent.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 3.3.

### 2: Implement

`agent` parameter and output field; `--agent` flag.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/... ./cli/...`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-21T15:52:38.581Z - find_sessions and session find take agent; results and get_session_context carry it; peers report marks non-Claude-Code agents; PROTOCOL.md updated
