---
id: 0283-hqm
title: The uninstall skill restores the status line and removes a settings.json hook mirror
type: bugs
status: complete
priority: "3"
created: "2026-12-23T05:42:32.597Z"
updated: "2026-12-23T06:28:36.915Z"
started: "2026-12-23T05:47:26.874Z"
completed: "2026-12-23T06:28:36.915Z"
tags:
  - uninstall
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/105
  stories:
    - ["0229-nqn", "included"]
  plans:
    - ["0033-tlp", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# The uninstall skill restores the status line and removes a settings.json hook mirror

## Problem Statement

`hooks/uninstall` restores the status line clued installed (`statusLine: true`) and removes a `settings.json` hook mirror written by `register-hooks --settings`; the `/clued-uninstall` skill does neither. After the skill removes `~/.claude/plugins/data/clued`, both point at a launcher and binary that no longer exist.

**Issue:** Found while doing 0229-nqn (skills/clued-uninstall/SKILL.md now names the gap; hooks/uninstall does it).

**Impact:** Claude Code keeps a status line and mirrored hooks that fail on every prompt until the user edits settings.json by hand.

## Steps

### 1: Mirror hooks/uninstall in the skill

Before the step that removes the data folder, the skill restores the status line and removes the settings mirror the way hooks/uninstall does (through hooks/lib/settings.sh: mode kept, symlink written through, nothing left on a jq failure), only for entries clued wrote.

### 2: Tests

plugin/skills_test.go pins the order (both before the data folder goes) and the commands.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin/`

## Work Log

### 2026-12-23T05:47:27.178Z - Started on branch fix/0283-uninstall-settings, stacked on fix/0229-uninstall-codex-hooks (PR #103).

### 2026-12-23T05:58:46.920Z - Implemented (2026-12-23): hooks/settings-cleanup holds the status-line restore and settings mirror removal; hooks/uninstall and the uninstall skill call it (commit f1341f3 on fix/0283-uninstall-settings). Review running.

### 2026-12-23T06:10:55.469Z - Review approved (no Critical/Important); fix round 1 (2709472): a failed settings.json write keeps statusline.json, a file with no clued hook is left as is, the test looks bash up. go test ./plugin/ and -race pass. Manual uninstall check left.

### 2026-12-23T06:11:24.838Z - PR #105 opened (2026-12-23), stacked on #103.

### 2026-12-23T06:18:59.493Z - PR #105 merged (2026-12-23). Left: the manual uninstall check.

### 2026-12-23T06:28:16.806Z - Manual criteria moved to 0285-bbw (2026-12-23, Robbie's request: all manual checks at the end, in one story).
