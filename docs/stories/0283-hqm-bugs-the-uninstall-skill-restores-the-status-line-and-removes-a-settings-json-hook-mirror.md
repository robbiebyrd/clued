---
id: 0283-hqm
title: The uninstall skill restores the status line and removes a settings.json hook mirror
type: bugs
status: pending
priority: "3"
created: "2026-12-23T05:42:32.597Z"
updated: "2026-12-23T05:42:32.597Z"
tags:
  - uninstall
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0229-nqn", "included"]
  plans:
    - ["0033-tlp", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test ./plugin/`
- [ ] [MANUAL] After `/clued-uninstall` on a machine with clued's status line and a settings mirror, settings.json holds neither and the user's own entries are unchanged

## Work Log
