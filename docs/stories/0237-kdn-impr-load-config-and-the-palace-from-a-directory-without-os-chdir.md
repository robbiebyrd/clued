---
id: 0237-kdn
title: Load config and the palace from a directory, without os.Chdir
purpose: Let hook listeners share one process by removing the two os.Chdir calls on the hook path.
type: impr
status: complete
priority: "2"
effort: S
created: "2026-12-22T16:27:26.412Z"
updated: "2026-12-22T17:00:29.951Z"
started: "2026-12-22T17:00:24.401Z"
completed: "2026-12-22T17:00:29.951Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-1
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 1
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  plans:
    - ["0037-krm", "included", ["1.1"]]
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

# Load config and the palace from a directory, without os.Chdir

## Problem Statement

`guardDirs` (write-guard) and status-review call `os.Chdir` to load the repository's config. That is safe only while each hook is its own process. Plan 0037-krm moves them into one dispatcher process, where a listener past its deadline keeps running while the next starts.

The full task, with interfaces, test names and exact values, is section 1.1 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

`TestLoadInFindsConfigAboveDirWithoutChdir`, `TestLoadInAnchorsDefaultsToDir`, `TestGuardDirsDoesNotChdir`, `TestStatusReviewDoesNotChdir`, as plan 0037-krm section 1.1 Step 1 gives them.

### 2: `config.LoadIn` and `App.initIn`

`config.LoadIn(dir, path)` starts discovery at `dir` and anchors relative directories to it when no file is found; `Load` calls it with the working directory. `(*App).initIn(ctx, dir)` opens the palace for `dir`.

### 3: Remove the `os.Chdir` blocks

`guardDirs` and status-review use `LoadIn` and `initIn`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./config/ ./cli/`
- [x] VERIFY: `cd mind-palace && ! grep -n "os.Chdir" cli/hook.go`

## Work Log

### 2026-12-22T17:00:28.775Z - Implemented on branch agent-hooks (0bedcdc, 4ce1eb3); review approved after one fix round (relative config paths anchored to the payload dir). go test ./config ./cli pass; no os.Chdir in cli/hook.go.
