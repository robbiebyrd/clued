---
id: 0210-b0v
title: Agent-neutral MCP instructions
purpose: clued's MCP servers describe themselves correctly to any agent, not only Claude Code.
type: impr
status: complete
priority: "3"
created: "2026-12-21T14:50:32.699Z"
updated: "2026-12-21T15:00:19.795Z"
started: "2026-12-21T14:57:52.149Z"
completed: "2026-12-21T15:00:19.795Z"
tags:
  - mcp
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
    - ["0032-z7t", "included", ["2.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Agent-neutral MCP instructions

## Problem Statement

`sessionmcp.Instructions`, `RemoteInstructions` and the tool descriptions say "Claude Code sessions", which is wrong once Codex sessions are captured and misleading for other MCP agents.

## Steps

### 1: Failing test

`TestInstructionsAreAgentNeutral` per plan 0032-z7t section 2.1.

### 2: Reword

"agent sessions (Claude Code, Codex)"; Claude Code-only sources (status-line limits, Claude Code OpenTelemetry) still named.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/sessionmcp`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-21T14:59:32.908Z - Reworded Instructions, RemoteInstructions and find_sessions to agent sessions (Claude Code, Codex); get_limits names Claude Code's status line; TestInstructionsAreAgentNeutral added.
