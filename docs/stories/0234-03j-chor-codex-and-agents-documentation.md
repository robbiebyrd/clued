---
id: 0234-03j
title: Codex and agents documentation
purpose: Users and contributors can find how Codex support works and what changed in the protocol.
type: chor
status: blocked
priority: "3"
created: "2026-12-21T14:51:03.706Z"
updated: "2026-12-22T17:52:12.111Z"
tags:
  - docs
  - codex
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
    - ["0033-tlp", "included", ["8.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex and agents documentation

## Problem Statement

PROTOCOL.md, CLAUDE.md and the README do not describe Codex support.

## Steps

### 1: Write `docs/codex.md`

Setup, `/hooks` review, capture, limits, restore, troubleshooting.

### 2: PROTOCOL.md and CLAUDE.md

Every new flag, key, route and package.

## Acceptance Criteria

- [ ] [MANUAL] `docs/codex.md` exists and README links it
- [ ] [MANUAL] PROTOCOL.md and CLAUDE.md name every new entrypoint and package of plan 0032-z7t

## Work Log

### 2026-12-22T17:52:11.700Z - Blocked (2026-12-22): runs last, after plan 0037-krm, plan 0038-vw4 and the transcript stories behind 0236-td7.
