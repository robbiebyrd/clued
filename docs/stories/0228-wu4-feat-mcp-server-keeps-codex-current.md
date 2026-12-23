---
id: 0228-wu4
title: MCP server keeps Codex current
purpose: A Codex-only user's launcher pointer and daemon stay right even when a hook is skipped.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:56.381Z"
updated: "2026-12-23T03:13:01.110Z"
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
    - ["0033-tlp", "included", ["6.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# MCP server keeps Codex current

## Problem Statement

Only Claude Code's session-start updates the pointer and starts the daemon; Codex starts the `clued` MCP server every session without a hook review.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 6.3.

### 2: Implement

`codex.EnsureCurrent`, called from the MCP server.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/agents/codex ./plugin`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:52:08.031Z - Blocked (2026-12-22): depends on the Codex hook installer of plan 0037-krm; rescope once it lands.

### 2026-12-23T03:13:01.110Z - Unblocked (2026-12-23): the Codex hook installer of plan 0037-krm is on main (v1.2.49). Rescope before starting.
