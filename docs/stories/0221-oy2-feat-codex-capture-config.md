---
id: 0221-oy2
title: Codex capture config
purpose: Codex capture can be turned on and pointed at Codex's folder.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:50.100Z"
updated: "2026-12-21T15:45:25.725Z"
started: "2026-12-21T15:39:38.924Z"
completed: "2026-12-21T15:45:25.725Z"
tags:
  - codex
  - config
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
    - ["0032-z7t", "included", ["5.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex capture config

## Problem Statement

There is no config for Codex capture or Codex's sessions folder.

## Steps

### 1: Failing tests

Defaults, env overrides, `CODEX_HOME`, existing keys unchanged.

### 2: Implement

`codexCapture`, `codexSessionsDir`; PROTOCOL.md.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-21T15:44:06.299Z - Added codexCapture and codexSessionsDir (CLUED_CODEX_CAPTURE, CLUED_CODEX_SESSIONS_DIR, CODEX_HOME), tests and PROTOCOL.md rows.
