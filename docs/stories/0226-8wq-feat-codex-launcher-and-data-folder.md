---
id: 0226-8wq
title: Codex launcher and data folder
purpose: Codex hooks run the current clued release from a stable command and never write into Codex's own plugin folder.
type: feat
status: rejected
priority: "3"
created: "2026-12-21T14:50:54.602Z"
updated: "2026-12-23T06:04:23.995Z"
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
    - ["0033-tlp", "included", ["6.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Codex launcher and data folder

## Problem Statement

The launcher reads only Claude Code's `plugin-root`, and the hooks honour `CLAUDE_PLUGIN_DATA`, which Codex sets to its own folder.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 6.1.

### 2: Implement

`--agent codex`, `plugin-root-codex`, data folder fixed for Codex.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:52:03.224Z - Blocked (2026-12-22): overlaps plan 0037-krm, whose Go installer registers Codex hooks through the stable launcher <data>/bin/clued-hook with install, check and uninstall (stories 0249-ud8, 0250-xbu). Rescope what is left once 0037-krm lands.

### 2026-12-23T03:12:58.641Z - Unblocked (2026-12-23): plan 0037-krm is on main (v1.2.49). Rescope what is left against hook install|check|uninstall --agent codex (stories 0249-ud8, 0250-xbu) before starting.

### 2026-12-23T03:26:47.374Z - Rejected as superseded (2026-12-23, accepted by Robbie): plan 0037-krm delivered it differently. Codex entries run <launcher> hook run --agent codex (agenthook/register/codex.go); the data folder is fixed at ~/.claude/plugins/data/clued (register.Resolve, hooks/register-hooks); one plugin-root replaces plugin-root-codex; the launcher follows a moved root and exits 0 on a missing one (TestCodexLauncherFollowsAMovedPluginRoot, TestCodexCheckReportsAnUnreachableLauncher); clued_agent is set by listenCapture. Stories 0249-ud8 and 0250-xbu. The stale-pointer case for Codex-only users moved to 0228-wu4.

### 2026-12-23T06:04:23.995Z - Rejected stands (2026-12-23): the Go installer of plan 0037-krm covers the launcher and data folder.
