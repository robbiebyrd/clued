---
id: 0227-zy3
title: Register Codex hooks in ~/.codex/hooks.json
purpose: Setup installs and removes clued's Codex hooks without touching anything else.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:55.156Z"
updated: "2026-12-23T03:12:19.011Z"
started: "2026-12-23T03:12:17.867Z"
completed: "2026-12-23T03:12:19.011Z"
tags:
  - codex
  - hooks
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
    - ["0033-tlp", "included", ["6.2"]]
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

# Register Codex hooks in ~/.codex/hooks.json

## Problem Statement

Codex hooks must live in `~/.codex/hooks.json` with commands that never change between releases, written safely and removed cleanly.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 6.2.

### 2: Implement

`hooks/codex-hooks.json`, `register-hooks --codex` / `--codex-off`, uninstall.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:46.879Z - Blocked (2026-12-22): design 0036-how replaces this story's approach (Codex events become an adapter of the agent-neutral hook library, not a translation into Claude Code's shape). Plan 0037-krm (in progress) carries it; do not start it from plan 0033. 0037-krm step 6.2 relinks it.

### 2026-12-22T19:21:16.764Z - Carried out by plan 1 of design 0036-how (0037-krm)

### 2026-12-23T03:12:11.143Z - Done by plan 0037-krm (v1.2.49, #97): hook install --agent codex (agenthook/register, story 0249-ud8) writes the trusted entries into ~/.codex/hooks.json, with check and uninstall; go test ./plugin and the full suite pass on main.
