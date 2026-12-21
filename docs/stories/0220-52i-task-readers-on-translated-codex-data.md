---
id: 0220-52i
title: Readers on translated Codex data
purpose: Prove every existing reader works on translated Codex sessions without changes.
type: task
status: pending
priority: "3"
created: "2026-12-21T14:50:48.237Z"
updated: "2026-12-21T14:50:48.237Z"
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
    - ["0032-z7t", "included", ["4.4"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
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
