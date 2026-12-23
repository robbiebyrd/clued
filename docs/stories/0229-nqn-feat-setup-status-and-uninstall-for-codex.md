---
id: 0229-nqn
title: Setup, status and uninstall for Codex
purpose: A user turns Codex capture on in one step and is told when Codex hooks stop running.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:57.369Z"
updated: "2026-12-23T03:13:04.445Z"
tags:
  - codex
  - setup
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
    - ["0033-tlp", "included", ["6.4"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Setup, status and uninstall for Codex

## Problem Statement

Setup, `check-setup`, `session status` and uninstall know nothing about Codex.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 6.4.

### 2: Setup skill

Opt-in, register, offer import, `/hooks` review.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin ./cli`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:52:05.477Z - Blocked (2026-12-22): overlaps plan 0037-krm, whose Go installer registers Codex hooks through the stable launcher <data>/bin/clued-hook with install, check and uninstall (stories 0249-ud8, 0250-xbu). Rescope what is left once 0037-krm lands.

### 2026-12-23T03:13:04.445Z - Unblocked (2026-12-23): plan 0037-krm is on main (v1.2.49). Rescope what is left against hook install|check|uninstall --agent codex (stories 0249-ud8, 0250-xbu) before starting.
