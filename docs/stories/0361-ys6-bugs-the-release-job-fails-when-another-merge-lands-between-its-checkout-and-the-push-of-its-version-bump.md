---
id: 0361-ys6
title: The release job fails when another merge lands between its checkout and the push of its version bump
purpose: Two merges in quick succession release without a failed run on main.
type: bugs
status: pending
priority: "4"
effort: S
created: "2026-12-28T17:25:25.105Z"
updated: "2026-12-28T17:25:25.105Z"
tags:
  - ci
  - release
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - .github/workflows/mind-palace.yml
      - scripts/release-plan.sh
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# The release job fails when another merge lands between its checkout and the push of its version bump

## Problem Statement

The `release` job of the Mind palace workflow checks out the latest main, commits `Release v<version> [skip ci]` and pushes it with `git push origin HEAD:main`. When another pull request is merged in the seconds between the checkout and the push, the push is rejected (`fetch first`) and the job fails. Seen on 2026-12-28: the run of the merge of pull request 210 failed at 17:22:40 UTC with `! [rejected] HEAD -> main (fetch first)` because pull request 212 was merged in that moment. Nothing is lost: the run of the later merge releases both changes, as the job's own check (`release-plan.sh --later`) intends. But the failed run stays red on main, and the version that it had planned is released a run later.

**Impact:** A red run on main that needs someone to look at it, and a release that comes one run later than it could.

## Steps

### 1: Decide

Whether the job tries the bump again on the new main (fetch, plan again, commit, push; a few times), or ends without an error when its push is rejected because main moved, and leaves the release to the later run as it does when it sees the later push before it starts.

### 2: Build

In `.github/workflows/mind-palace.yml`; `scripts/release-plan.sh` already knows whether a later push starts a run of its own.

### 3: Guide

`docs/development.md`, the part on the release job, and the releases part of `docs/agents/working-on-clued.md`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin` passes (the tests that read the workflow and `release-plan.sh`)
- [ ] [MANUAL] Two pull requests merged within a few seconds of the first one's release job both end green, and every change is in a release

## Files

- `.github/workflows/mind-palace.yml`
- `scripts/release-plan.sh`

## Work Log
