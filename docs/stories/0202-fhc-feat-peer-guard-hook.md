---
id: 0202-fhc
title: 'peer-guard: warn before an edit to a file another agent edited'
purpose: Tell an agent, at the moment it edits a file, that another live agent edited the same file in the last 30 minutes.
type: feat
status: in_progress
priority: "3"
created: "2026-12-19T01:15:38.370Z"
updated: "2026-12-19T02:26:52.229Z"
started: "2026-12-19T02:26:52.229Z"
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
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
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

- [ ] VERIFY: An edit to a file another agent edited in the last 30 minutes gets the warning as `additionalContext`; the agent that made the edit does not
- [ ] VERIFY: The hook never denies, always exits 0, and stays silent past its 400 ms budget
- [ ] VERIFY: The same agent and file are warned at most once in 10 minutes; `peerGuard: false` and `CLUED_PEER_GUARD=off` turn it off
- [ ] VERIFY: It is registered exactly once in `hooks/hooks.json` (`plugin/hooks_layout_test.go`) and documented in PROTOCOL.md
- [ ] [MANUAL] A live run with two subagents editing the same file shows the warning
- [ ] VERIFY: `go test -race ./...` passes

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
