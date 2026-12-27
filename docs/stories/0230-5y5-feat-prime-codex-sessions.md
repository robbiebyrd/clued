---
id: 0230-5y5
title: Prime Codex sessions
purpose: Codex sessions start with clued's context report.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:57.979Z"
updated: "2026-12-23T03:26:48.893Z"
started: "2026-12-23T03:12:25.665Z"
completed: "2026-12-23T03:12:26.029Z"
tags:
  - codex
  - prime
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
    - ["0033-tlp", "included", ["7.1"]]
    - ["0037-krm", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Prime Codex sessions

## Problem Statement

`hook prime` answers only Claude Code, and Codex caps injected context at `additionalContextLimit` (2500 tokens by default).

## Steps

### 1: Failing tests

Per plan 0032-z7t section 7.1.

### 2: Size the limit

Measure the report and set `additionalContextLimit` in `hooks/codex-hooks.json`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./cli`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:48.511Z - Blocked (2026-12-22): design 0036-how replaces this story's approach (Codex events become an adapter of the agent-neutral hook library, not a translation into Claude Code's shape). Plan 0037-krm (in progress) carries it; do not start it from plan 0033. 0037-krm step 6.2 relinks it.

### 2026-12-22T19:21:18.637Z - Carried out by plan 1 of design 0036-how (0037-krm)

### 2026-12-23T03:12:22.857Z - Done by plan 0037-krm (v1.2.49, #97): the prime listener runs for Codex SessionStart through hook run --agent codex and the listener registry (story 0246-yi6); go test ./cli and the full suite pass on main.

### 2026-12-23T03:26:48.893Z - Note (2026-12-23): step 2 (measuring Codex's additionalContext limit) was not done; codex.ContextLimit is still marked unverified in agenthook/codex/capability.go. Moved to 0233-2so as a manual criterion.
