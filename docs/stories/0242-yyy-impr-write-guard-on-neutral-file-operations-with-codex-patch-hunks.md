---
id: 0242-yyy
title: write-guard on neutral file operations, with Codex patch hunks
purpose: Make write-guard protect plans and stories from Codex edits exactly as it does from Claude Code's.
type: impr
status: complete
priority: "2"
effort: L
created: "2026-12-22T16:27:31.199Z"
updated: "2026-12-22T17:20:25.742Z"
started: "2026-12-22T17:04:17.256Z"
completed: "2026-12-22T17:20:25.742Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-4
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 7
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0240-vkv", "depends"]
    - ["0231-9nr", "included"]
  plans:
    - ["0037-krm", "included", ["3.1"]]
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

# write-guard on neutral file operations, with Codex patch hunks

## Problem Statement

`hookguard.CheckWrite` switches on Claude Code tool names. A Codex patch carries about three lines of context around each change; treating that context as replaced text would deny a body edit just below the H1 or the front matter. This is the guard rework story 0231-9nr needed.

The full task, with interfaces, test names and exact values, is section 3.1 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Convert the existing tests

Each case decodes the same Claude Code payload through the adapter and asserts the same deny or allow and the same reason text; no expected string changes.

### 2: Failing Codex tests

The eight cases of plan 0037-krm section 3.1 Step 2 (create, context touching the H1 allowed, H1 removed denied, insertion after the front matter denied, delete, move, mixed patch, shell argv `rm`).

### 3: `CheckWrite(WriteCall, Dirs) *Verdict`

Rules per op as the plan lists them; a hunk that cannot be located in the file is denied.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./hookguard/`
- [x] [MANUAL] No expected string in the pre-existing write-guard tests changed (`git diff` of `hookguard/write_test.go` shows only how inputs are built)

## Work Log

### 2026-12-22T17:04:18.268Z - Implemented on branch agent-hooks-3.1 (7a1b38c). Review: no regression for real Claude payloads; Important findings on Codex shell bypass (cumulative cd resolution, non-heredoc apply_patch invocations, writeCallFor setting Command for any tool) plus hunk-header trimming; fix round 1 dispatched.

### 2026-12-22T17:20:24.871Z - Review approved after 3 fix rounds (7a1b38c, dfb493d, 6267001, ff6647a), merged into agent-hooks (4ccf338). Closed: cumulative/quoted cd, heredoc-body stripping via shared agenthook.StripHeredocBodies, non-heredoc apply_patch forms, hunk-header whitespace, command only for shell tools. Deliberate fail-closed changes: a Write/Edit/MultiEdit/NotebookEdit naming no file is denied (was allowed); expected strings otherwise unchanged. Parked (contrived decoy-terminator holes, reviewer: guard is a speed bump not a sandbox): backslash-escaped <<, <<'E''F' style delimiters, quote-state scanner.
