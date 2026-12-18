---
id: 0183-61s
title: BUILD lists the projects one level down and mise.toml
purpose: A monorepo's BUILD section must name the toolchains of its modules.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-18T15:05:50.890Z"
updated: "2026-12-18T15:41:03.543Z"
started: "2026-12-18T15:06:45.916Z"
completed: "2026-12-18T15:41:03.543Z"
tags:
  - context
  - prime
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  specs:
    - docs/plans/0024-g0c-dsgn-context-report-accuracy.md
  plans:
    - ["0025-tb2", "included", ["3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# BUILD lists the projects one level down and mise.toml

## Problem Statement

`DetectBuildTool` checks five markers at the repository root only, so this repository (`mind-palace/go.mod`, `vscode-extension/package.json`, `mise.toml`) reports `no build tool detected`.

**Issue:** mind-palace/collect/envprobe/envprobe.go:190

## Steps

### 1: Failing tests

`TestDetectBuildToolFindsSubdirectoryProjects`, `TestDetectBuildToolRootFirst`, `TestDetectBuildToolCapsProjects`, `TestBuildFingerprintFollowsSubdirectoryMarkers` (plan 0025-tb2, 3.1).

### 2: Implement

Root first, then immediate subdirectories sorted (skip dot dirs, symlinks, `node_modules`, `vendor`, `testdata`), label suffix ` (<dir>/)`, cap 8, `=== mise (mise.toml) ===`; `BuildMarkerPaths()` feeds the build source fingerprint.

### 3: Verify and commit

`go test -race ./collect/...`, gofmt, vet; signed-off commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./collect/envprobe/ ./collect/ctxsource/`
- [x] BUILD on this repository lists `=== Go Project (mind-palace/) ===`, `=== Node Project (vscode-extension/) ===` and `=== mise (mise.toml) ===`; a root-only project renders as before.

## Files

- `mind-palace/collect/envprobe/envprobe.go`
- `mind-palace/collect/ctxsource/sources.go`

## Work Log

### 2026-12-18T15:15:27.286Z - Implemented by a parallel agent in worktree ctx/0183-build (13912ea), cherry-picked as ee5ed41. Security review of that commit: version commands ran in each subdirectory, so a subdirectory toolchain pin could fetch/run a toolchain; fixed in 1de9fdf (commands run in the root, test asserts the directory). The BUILD render check stays open for story 0187's run on the merged branch.

### 2026-12-18T15:40:57.309Z - Render on the merged branch: BUILD lists "=== Go Project (mind-palace/) ===", "=== Node Project (vscode-extension/) ===" and "=== mise (mise.toml) ===".
