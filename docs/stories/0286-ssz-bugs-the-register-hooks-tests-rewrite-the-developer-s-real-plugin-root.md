---
id: 0286-ssz
title: The register-hooks tests rewrite the developer's real plugin-root
purpose: Running the plugin tests never changes the developer's own Claude Code setup.
type: bugs
status: complete
priority: "2"
created: "2026-12-23T06:47:29.119Z"
updated: "2026-12-23T06:52:54.793Z"
started: "2026-12-23T06:48:35.391Z"
completed: "2026-12-23T06:52:47.962Z"
tags:
  - tests
  - hooks
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/109
progress:
  "1":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# The register-hooks tests rewrite the developer's real plugin-root

## Problem Statement

`registerHooksWith` (`mind-palace/plugin/register_hooks_test.go`) runs `hooks/register-hooks` with the developer's real `HOME`. It sets `CLAUDE_CONFIG_DIR` and `CLAUDE_PLUGIN_DATA` to temporary folders, but the script always writes the launcher and `plugin-root` of clued's own data folder under `HOME` as well.

**Issue:** Found on 2026-12-23 while working on 0228-wu4: the file named a worktree twice, minutes after it had been restored.

**Impact:** Every `go test ./plugin/` on a developer machine points `~/.claude/plugins/data/clued/plugin-root` at the checkout under test. Hooks that run through the launcher (the status line, every Codex hook) then run that checkout, and go silent once it is removed, until the next Claude Code session start writes the file again.

## Steps

### 1: Give the tests a temporary HOME

Set `HOME` in `registerHooksWith`, and check that no other plugin test runs a hook script with the real one.

## Acceptance Criteria

- [x] Running the register-hooks tests leaves `~/.claude/plugins/data/clued/plugin-root` untouched (same inode and modification time)
- [x] VERIFY: `cd mind-palace && go test ./plugin/`

## Work Log

### 2026-12-23T06:48:40.863Z - Fixed (2026-12-23), PR #109: the helper runs register-hooks under a temporary HOME unless the test set its own. The whole plugin suite leaves the real plugin-root, settings.json and ~/.codex unchanged.

### 2026-12-23T06:52:54.793Z - Merged to main in PR #109.
