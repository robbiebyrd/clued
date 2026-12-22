---
id: 0225-17h
title: Backfill Codex sessions and key multi-file sessions
purpose: Past Codex sessions can be imported, and no line is lost when one session spans several rollout files.
type: feat
status: blocked
priority: "3"
created: "2026-12-21T14:50:53.581Z"
updated: "2026-12-22T17:52:01.271Z"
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
    - ["0033-tlp", "included", ["5.5"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Backfill Codex sessions and key multi-file sessions

## Problem Statement

Backfill walks only `~/.claude/projects`; if Codex writes several files per session id, `seq` collisions would drop lines silently.

## Steps

### 1: Fix the key

From the 1.2 findings, before any Codex data is stored; rule in `doc.go`.

### 2: Failing tests and implement

`session backfill --codex`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/backfill ./session/daemon`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:52:00.817Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.
