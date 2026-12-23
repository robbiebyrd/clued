---
id: 0229-nqn
title: The uninstall skill removes clued's Codex hooks
purpose: A user turns Codex capture on in one step and is told when Codex hooks stop running.
type: bugs
status: complete
priority: "3"
created: "2026-12-21T14:50:57.369Z"
updated: "2026-12-23T06:28:41.143Z"
started: "2026-12-23T05:34:49.941Z"
completed: "2026-12-23T06:28:41.143Z"
tags:
  - codex
  - setup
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
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/103
  plans:
    - ["0033-tlp", "included", ["6.4"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# The uninstall skill removes clued's Codex hooks

## Problem Statement

Rescoped 2026-12-23 after plan 0037-krm (Robbie accepted the rescope). Setup, check and the non-interactive uninstall already handle Codex: `skills/clued-setup` registers the hooks, `hooks/check-setup` runs `hook check --agent codex`, the prime report shows their state (`codexHooksState`), and `hooks/uninstall:287-322` runs `hook uninstall --agent codex` from the install record. The `/clued-uninstall` skill does not: it never mentions Codex, its Step 5 removes `~/.claude/plugins/data/clued` (the launcher and `codex-hooks.json` with it), and its line 130 claims `hooks/uninstall` "does the same".

**Impact:** after `/clued-uninstall`, `~/.codex/hooks.json` keeps clued's entries (and their trust rows) pointing at a missing launcher, and the record needed to remove them is gone.

Moved elsewhere: offering `session backfill --codex` goes to 0225-17h (waits on 0236-td7); reporting skipped hooks from the daemon goes to 0223-pzk; there is no `session status` command, `hook check --agent codex` covers hook state.

## Steps

### 1: The skill removes the Codex hooks first

When `~/.claude/plugins/data/clued/codex-hooks.json` exists, the skill offers to remove clued's Codex hooks and runs `scripts/clued hook uninstall --agent codex --record-file …` before any step that deletes the data folder; when that fails it keeps a copy of the record (as `hooks/uninstall` does) and says where. Fix line 130.

### 2: Tests and the real check

`plugin/skills_test.go` checks the order and the failure wording; then a real `/clued-uninstall` on a machine with Codex hooks.

## Acceptance Criteria

- [x] The skill detects the Codex install record and runs `hook uninstall --agent codex` before any step that removes `~/.claude/plugins/data/clued` (test on the skill's order)
- [x] The skill says what happens when that command fails: the record is kept and its location named (test)
- [x] VERIFY: `cd mind-palace && go test ./plugin`

## Work Log

### 2026-12-22T17:52:05.477Z - Blocked (2026-12-22): overlaps plan 0037-krm, whose Go installer registers Codex hooks through the stable launcher <data>/bin/clued-hook with install, check and uninstall (stories 0249-ud8, 0250-xbu). Rescope what is left once 0037-krm lands.

### 2026-12-23T03:13:04.445Z - Unblocked (2026-12-23): plan 0037-krm is on main (v1.2.49). Rescope what is left against hook install|check|uninstall --agent codex (stories 0249-ud8, 0250-xbu) before starting.

### 2026-12-23T03:26:10.187Z - Rescoped (2026-12-23, accepted by Robbie) to the one gap left: /clued-uninstall deletes the data folder without removing clued's Codex hooks. Setup, check, prime and hooks/uninstall already handle Codex. Backfill offer moved to 0225-17h, missing-hook report to 0223-pzk. Type changed to bugs.

### 2026-12-23T05:34:51.111Z - Started on branch fix/0229-uninstall-codex-hooks (implementer subagent).

### 2026-12-23T05:46:20.425Z - Done in 3a04ff7 and 96d9c8a (review: one Important, fixed; the minors taken): the skill detects codex-hooks.json, offers the removal, checks then runs hook uninstall --agent codex before any step that removes the data folder or the launcher, keeps a 0600 copy of the record in ~/.clued-uninstall when it fails and the folder goes, and says what hooks/uninstall does and does not do. Tests in plugin/skills_test.go; go test ./plugin passes. Open: the [MANUAL] real uninstall. Status line and settings mirror gap: story 0283-hqm.

### 2026-12-23T05:46:45.819Z - Pull request #103.

### 2026-12-23T06:18:56.360Z - PR #103 merged (2026-12-23, release v1.2.50). Left: the manual uninstall check.

### 2026-12-23T06:28:15.433Z - Manual criteria moved to 0285-bbw (2026-12-23, Robbie's request: all manual checks at the end, in one story).
