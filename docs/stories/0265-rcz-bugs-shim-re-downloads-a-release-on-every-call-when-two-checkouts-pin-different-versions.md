---
id: 0265-rcz
title: Shim re-downloads a release on every call when two checkouts pin different versions
type: bugs
status: in_progress
priority: "3"
created: "2026-12-22T20:53:32.700Z"
updated: "2026-12-23T06:52:58.182Z"
started: "2026-12-23T06:52:58.182Z"
tags: []
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Shim re-downloads a release on every call when two checkouts pin different versions

## Problem Statement

`scripts/clued` keeps one release under `<data dir>/bin/releases/` and removes every other one after a download (`scripts/clued:189-190`). Two checkouts of the plugin on one machine whose `.claude-plugin/plugin.json` pin different versions (a worktree that merged main at v1.2.47 beside a main checkout still at v1.2.45) delete each other's copy, so every call from either one downloads and verifies the release again (`clued: downloading mind-palace v1.2.47` on each hook event and each CLI call).

**Impact:** Each hook event and CLI call pays a GitHub download plus a SHA256SUMS check, hooks run slower and fail when offline, and the two checkouts never settle. Seen 2026-12-22 on dev.keepinghistory.org with /home/robbiebyrd/clued (1.2.45) and /home/robbiebyrd/clued-wt-hooks (1.2.47).

## Steps

### 1: Keep the releases other checkouts still pin

Prune only releases no `plugin.json` on the machine pins any more: record each checkout's pinned version in `<data dir>/releases.json` (path → version) when it resolves, and remove a release only when no recorded checkout pins it and it is older than, say, 7 days. Or simply keep the two newest releases.

### 2: Test

In `plugin/` a shim test with two fake checkouts pinning two versions against a local `CLUED_RELEASE_URL`: alternating calls download each release once.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin/ -run Shim`
- [ ] [MANUAL] Alternating `scripts/clued --locate` from two checkouts pinned to different released versions prints no `downloading` line after the first call of each

## Work Log
