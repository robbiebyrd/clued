---
id: 0202-fhc
title: 'peer-guard: warn before an edit to a file another agent edited'
purpose: Tell an agent, at the moment it edits a file, that another live agent edited the same file in the last 30 minutes.
type: feat
status: complete
priority: "3"
created: "2026-12-19T01:15:38.370Z"
updated: "2026-12-19T03:04:53.730Z"
started: "2026-12-19T02:26:52.229Z"
completed: "2026-12-19T03:04:53.730Z"
tags:
  - hooks
  - peers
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
    - docs/plans/0028-yf9-dsgn-peers-budget-and-impact-context-reports.md
  stories:
    - ["0193-qlr", "depends"]
    - ["0196-cca", "depends"]
  plans:
    - ["0029-8t0", "included", ["8.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# peer-guard: warn before an edit to a file another agent edited

## Problem Statement

The `peers` report shows overlaps only when someone renders it. Two agents editing the same file find out at merge time. A PreToolUse warning on the edit itself reaches the agent at the moment it matters, without blocking it.

**Impact:** Parallel agents, subagents of one session included, overwrite or duplicate each other's work in shared files.

## Steps

### 1: Failing hookguard tests

Cover the cases in plan 0029-8t0 section 8.1, step 1: match, no match, self, stale snapshot refresh, the 400 ms budget, the 10-minute repeat suppression, and the `peerGuard` switch and env override.

### 2: Rules and entrypoint

Put the rules in `hookguard/peerguard.go` and the translation in `cli/hook_peer_guard.go`. The hook prints bare hook JSON with `additionalContext` or nothing, never denies, and always exits 0. Snapshot and state files are written 0600 with a temp file and rename, under a 0700 folder.

### 3: Register and document

Register it once in `hooks/hooks.json` (PreToolUse, `Write|Edit|MultiEdit|NotebookEdit`), and add `peerGuard` to `session.Config` with `CLUED_PEER_GUARD`. Document it in PROTOCOL.md and the README's hook list.

### 4: Run and try

Run `go test -race ./hookguard/ ./cli/ ./session/ ./plugin/`. Then have two subagents edit the same file in worktrees, and record the warning in the work log.

## Acceptance Criteria

- [x] VERIFY: An edit to a file another agent edited in the last 30 minutes gets the warning as `additionalContext`; the agent that made the edit does not
- [x] VERIFY: The hook never denies, always exits 0, and stays silent past its 400 ms budget
- [x] VERIFY: The same agent and file are warned at most once in 10 minutes; `peerGuard: false` and `CLUED_PEER_GUARD=off` turn it off
- [x] VERIFY: It is registered exactly once in `hooks/hooks.json` (`plugin/hooks_layout_test.go`) and documented in PROTOCOL.md
- [~] [MANUAL] A live run with two subagents editing the same file shows the warning
- [x] VERIFY: `go test -race ./...` passes

## Files

- `mind-palace/hookguard/peerguard.go` - new: rules
- `mind-palace/hookguard/peerguard_test.go` - new
- `mind-palace/cli/hook_peer_guard.go` - new: entrypoint
- `hooks/hooks.json` - registration
- `mind-palace/session/config.go` - peerGuard key
- `mind-palace/plugin/hooks_layout_test.go` - layout
- `PROTOCOL.md` - hook and config key
- `README.md` - hook list

## Work Log

### 2026-12-19T03:04:36.491Z - Done in c44b91e plus 61926aa, merged at 2958c71, then 94df6b0. hook peer-guard warns once per 10 minutes per agent and file and never blocks. The snapshot is <config dir>/peers/<slug>.json, refreshed after 20 s. The path matcher is in the new pathmatch package. Budget: 400 ms local and 800 ms remote; on a miss or failure it warns from a snapshot up to 2 minutes old. Fresh lookups against Clued Cloud took 157-675 ms. Security review fixes: peer-recorded text goes through ctxsource.SafeField (Cc, Cf, Zl, Zp, variation selectors, default-ignorables and noncharacters escaped; 200/64-byte caps) in both the warning and the peers report; the warning names the local path; a peer path with hidden characters never matches. Until Clued Cloud stores agent_id, subagent edits are attributed to the main thread (PROTOCOL 2.6). Criterion 5 is moved to 0198-42x. The 400 ms in criterion 2 is now 400/800 ms with the snapshot fallback.
