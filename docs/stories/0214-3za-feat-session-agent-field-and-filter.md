---
id: 0214-3za
title: Session agent field and filter
purpose: Every session says which agent produced it and queries can filter on it.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:37.925Z"
updated: "2026-12-21T14:50:37.925Z"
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
    - ["0032-z7t", "included", ["3.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Session agent field and filter

## Problem Statement

Sessions carry no agent; Codex and Claude Code sessions would be indistinguishable once both are captured.

## Steps

### 1: Conformance case

In `sessiontest` per plan 0032-z7t section 3.1.

### 2: Implement

`Session.Agent`, `AgentName()`, `SessionQuery.Agents` in memsession and mongosession; Claude Code documents keep no `agent` key.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/...`
- [ ] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log
