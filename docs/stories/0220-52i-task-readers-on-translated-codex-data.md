---
id: 0220-52i
title: Readers on translated Codex data
purpose: Prove every existing reader works on translated Codex sessions without changes.
type: task
status: blocked
priority: "3"
created: "2026-12-21T14:50:48.237Z"
updated: "2026-12-22T22:28:28.782Z"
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
    - ["0033-tlp", "included", ["4.4"]]
    - ["0038-vw4", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Readers on translated Codex data

## Problem Statement

Approach A promises that activities, search, file history, render, digest, budget, code sync, live state and peers work unchanged on Codex data; nothing checks it yet.

## Steps

### 1: Tests

Per plan 0032-z7t section 4.4, memory store and Mongo.

### 2: Fix in the translator

Not in the readers, unless the reader has a bug for Claude Code too.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/... ./cli/...`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:53.609Z - Blocked (2026-12-22): design 0036-how replaces this story's approach (Codex events become an adapter of the agent-neutral hook library, not a translation into Claude Code's shape). The hook-event readers are carried by plan 0038-vw4; the transcript readers wait on story 0236-td7 (agent-neutral transcript model). Do not start it from plan 0033.

### 2026-12-22T19:21:21.507Z - Carried out by plan 2 of design 0036-how (0038-vw4)

### 2026-12-22T22:28:28.782Z - Hook-event half carried out by plan 2 of design 0036-how (0038-vw4): file_history, peers and search_commands read agent_event rows for Codex as for Claude Code. The transcript half waits on 0236-td7 (agent-neutral transcript model).
