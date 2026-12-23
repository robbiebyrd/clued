---
id: 0228-wu4
title: Codex-only setups keep a daemon and a current launcher
purpose: A Codex-only user's launcher pointer and daemon stay right even when a hook is skipped.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:56.381Z"
updated: "2026-12-23T07:08:37.735Z"
started: "2026-12-23T05:50:26.856Z"
completed: "2026-12-23T07:08:37.394Z"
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
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/113
  stories:
    - ["0263-xg5", "depends"]
  plans:
    - ["0033-tlp", "included", ["6.3"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Codex-only setups keep a daemon and a current launcher

## Problem Statement

Rescoped 2026-12-23 after plan 0037-krm (Robbie accepted the rescope). The Go installer (0249-ud8, 0250-xbu) registers Codex hooks through the stable launcher `<data>/bin/clued-hook`, which reads `plugin-root`. Two gaps remain for a user who runs Codex without Claude Code:

- **No daemon.** Only Claude Code's `hooks/session-start` starts (and replaces) the local daemon. Codex capture posts to the daemon and falls back to the WAL (`cli/daemon_post.go`), so in local mode a Codex-only user's events sit in `events.wal` until something else starts a daemon.
- **Stale launcher.** `plugin-root` is refreshed only by `hooks/register-hooks`. A plugin update that removes the old folder turns every Codex hook into a silent no-op (the launcher exits 0 when the root is missing).

**Impact:** Codex-only users lose capture in local mode, and silently lose every hook after an update.

## Steps

### 1: Start the daemon from Codex's session start (local mode)

The Codex background run on `session.start` starts the daemon when none answers, the way `hooks/session-start` does (pinned binary through the launcher, the same pid and lock rules, replace an older daemon by its binary marker). Remote mode, `CLUED_NO_CAPTURE=1` or no Codex install record: nothing is started. Document it in PROTOCOL.md.

### 2: Repair plugin-root from the plugin's MCP server (after 0263-xg5)

An MCP server started from a Codex plugin folder rewrites `plugin-root` when the Codex install record exists and the current value names no clued plugin; a value naming a valid clued root is never overwritten (Claude Code shares the file). Verify first that Codex removes the old cache folder on upgrade (plan 0033 assumes it).

## Acceptance Criteria

- [x] With the Codex record present, local mode and no daemon, one Codex `SessionStart` background run starts exactly one daemon and the event reaches the store (test)
- [x] Remote mode, `CLUED_NO_CAPTURE=1`, or no Codex record: no daemon is started (test)
- [x] A `plugin-root` naming a removed folder is repaired by an MCP server started from a Codex plugin folder; one naming a valid root is left byte-identical (test)
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:52:08.031Z - Blocked (2026-12-22): depends on the Codex hook installer of plan 0037-krm; rescope once it lands.

### 2026-12-23T03:13:01.110Z - Unblocked (2026-12-23): the Codex hook installer of plan 0037-krm is on main (v1.2.49). Rescope before starting.

### 2026-12-23T03:26:09.811Z - Rescoped (2026-12-23, accepted by Robbie): what is left after 0249-ud8/0250-xbu is starting the daemon for Codex-only users (step 1, startable) and repairing plugin-root from the plugin's MCP server (step 2, after 0263-xg5).

### 2026-12-23T05:50:29.067Z - Started step 1 (2026-12-23): the daemon start for Codex-only users, off main in its own worktree; step 2 waits for 0263-xg5's code to reach main.

### 2026-12-23T06:04:25.230Z - Step 1 (Codex session start starts the daemon) in progress on feat/0228-codex-daemon-start.

### 2026-12-23T06:22:16.019Z - Step 1 implemented (0747595 on feat/0228-codex-daemon-start), review running. Step 2's premise checked in Codex's source (rust-v0.179.0, codex-rs/core-plugins/src/manager/cache_refresh_tests.rs: refresh_non_curated_plugin_cache_replaces_existing_local_version_with_manifest_version): a plugin cache refresh installs the new version folder and removes the old one, so a plugin-root naming the old Codex folder goes stale on update. Step 2 is unblocked (0263-xg5 on main via #104).

### 2026-12-23T06:23:10.773Z - Step 2 started (2026-12-23) on feat/0228-plugin-root-repair.

### 2026-12-23T06:28:15.161Z - Manual criteria moved to 0285-bbw (2026-12-23, Robbie's request: all manual checks at the end, in one story).

### 2026-12-23T06:35:11.459Z - Step 1 reviewed (2026-12-23): spec met, 2 Important findings (a context that ends mid-start clears daemon.binary and launches next to a healthy daemon; a dev rebuild is not noticed) and 6 Minor; fix round 1 running. Step 2 implemented (4b04d64 on feat/0228-plugin-root-repair), review running.

### 2026-12-23T06:39:08.949Z - Step 2 reviewed (2026-12-23): approved, 6 Minor findings, fix round 1 running.

### 2026-12-23T06:49:02.458Z - Step 2 done (2026-12-23), PR #110: fix round 1 (e282566) answers all six review findings; suites pass. Not tried with a real Codex update (0285-bbw).

### 2026-12-23T06:52:55.342Z - Step 2 merged to main in PR #110. Step 1 (daemon start) is rebased, its review findings are fixed, and it is in re-review.

### 2026-12-23T07:05:21.294Z - Step 1 re-reviewed (all seven findings addressed); three small follow-up fixes added; PR #113 open.

### 2026-12-23T07:08:37.735Z - Merged to main in PR #113.
