---
id: 0232-cau
title: Restore Codex sessions
purpose: A captured Codex session can be written back and resumed with `codex resume`.
type: feat
status: blocked
priority: "3"
created: "2026-12-21T14:50:59.808Z"
updated: "2026-12-22T17:52:02.767Z"
tags:
  - codex
  - restore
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
    - ["0033-tlp", "included", ["7.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Restore Codex sessions

## Problem Statement

`session/restore` writes only Claude Code transcripts under `~/.claude/projects`.

## Steps

### 1: Failing tests

Byte-identical round trip, multi-file, missing original fails cleanly.

### 2: Apply the 1.2 resume finding

State database if needed.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/restore ./session/sessionmcp`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:52:01.614Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.
