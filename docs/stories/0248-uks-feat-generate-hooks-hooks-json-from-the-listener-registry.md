---
id: 0248-uks
title: Generate hooks/hooks.json from the listener registry
purpose: Make the listener declarations the one source of Claude Code's hook registrations.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:40.671Z"
updated: "2026-12-22T18:33:43.506Z"
started: "2026-12-22T18:12:06.720Z"
completed: "2026-12-22T18:33:43.506Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-7
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 12
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0246-yi6", "depends"]
  plans:
    - ["0037-krm", "included", ["5.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Generate hooks/hooks.json from the listener registry

## Problem Statement

`hooks/hooks.json` is written by hand, so a listener's tool kinds and the matcher that starts its process can drift apart.

The full task, with interfaces, test names and exact values, is section 5.3 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

`TestHooksJSONIsGenerated`, `TestClaudeMatcherIsUnionOfToolKinds`; update `hooks_json_test.go`, `hooks_layout_test.go`, `register_hooks_test.go`, `uninstall_test.go` to the `hook run` command with their intent kept.

### 2: `register.ClaudeHooksJSON` and `hook generate`

Per event: static bash entries, at most one sync entry (matcher = union of tool names, timeout = sum of deadlines + 2 s), one async `event-relay` entry except on `SessionStart`.

### 3: Generate

`go generate ./cli`; the diff changes only the four synchronous commands and adds timeouts.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./cli/ ./plugin/`
- [x] VERIFY: `cd mind-palace && go generate ./cli && git diff --exit-code ../hooks/hooks.json`

## Work Log

### 2026-12-22T18:29:10.612Z - Implemented on agent-hooks-5.3 (939ad7a, fix e83414f); review approved after one fix round: timeouts derived from listener deadlines + 20 s margin (27/23/23/22) for cold-start download, atomic hook generate --out, shared POSIX Quote helper with tests. Parked: quote.go doc comment still has a typographic closing quote; hook_generate_test.go import grouping; symlinked --out is replaced by a regular file (untested); codex error text names 'hook install --agent codex' (lands in 5.4); Quote is POSIX-only (Windows is 5.4's call).

### 2026-12-22T18:33:41.445Z - Merged into agent-hooks. On the merged tree: go generate ./cli leaves hooks/hooks.json unchanged; go test -race ./cli ./agenthook/... ./hookguard pass; go test ./plugin passes (123 s).
