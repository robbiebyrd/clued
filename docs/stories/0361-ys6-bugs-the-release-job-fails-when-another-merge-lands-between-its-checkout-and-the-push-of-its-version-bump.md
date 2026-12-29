---
id: 0361-ys6
title: The release job fails when another merge lands between its checkout and the push of its version bump
purpose: Two merges in quick succession release without a failed run on main.
type: bugs
status: complete
priority: "4"
effort: S
created: "2026-12-28T17:25:25.105Z"
updated: "2026-12-28T18:38:57.024Z"
started: "2026-12-28T18:01:32.331Z"
completed: "2026-12-28T18:38:57.024Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test ./plugin` passes (the tests that read the workflow and `release-plan.sh`)

## Files

- `.github/workflows/mind-palace.yml`
- `scripts/release-plan.sh`

## Work Log

### 2026-12-28T18:01:35.203Z - Step 1, decided by Robbie on 2026-12-28 in the question dialog: when its push is rejected, the job fetches main, plans the version again and pushes, a few times. An Opus agent builds it on branch fix/0361-release-push-retry. The pull request is left for Robbie to read and merge: it changes the release workflow.

### 2026-12-28T18:19:52.874Z - Built by an Opus agent and reviewed by the lead; commit 00faa9c2, pull request 219. It is left for Robbie to read and merge, as said in the question: it changes how releases are made, and its merge is itself a release. The step's logic moved from the workflow into scripts/release-bump.sh. A try takes the latest main, asks release-plan.sh again (the check for a later push that starts its own run included), bumps, commits and pushes; a push rejected because main moved starts the next try, five in all; any other failure of the push fails the job at once. The outputs are written once, about the last try. Ten tests in mind-palace/plugin/release_bump_test.go run it with real bash and git against a local bare remote: a code merge in the gap (ends green, the later run releases), a documents-only merge in the gap (bumps again and pushes), main keeps moving (fails, no bump reaches main), a push that fails otherwise (fails at once), and a version planned again on the second try. go test -race -count=1 ./plugin passed. Checked only by reading: the step in a real run of GitHub Actions, and GitHub's wording when main moves during the push itself. The manual criterion stays open until two real merges land close together.

### 2026-12-28T18:31:27.639Z - Robbie allowed the merge on 2026-12-28 (any pull request that passes its checks). Pull request 219 was merged as 38c91c33 after all 19 checks passed; go test ./plugin passed on the agent's machine with the race detector and in CI. The merge's own run on main is the first real run of scripts/release-bump.sh.

### 2026-12-28T18:35:59.249Z - The manual criterion (two merges within seconds of each other both end green) moved to 0285-bbw on 2026-12-28, by Robbie's rule for checks that only a real event can show. The first real run of scripts/release-bump.sh, the run of this story's own merge, ended its step green and pushed Release v1.2.95 to main; that shows the normal path in GitHub Actions, including the fetch with the credentials of the checkout. The retry itself has not happened in a real run yet.

### 2026-12-28T18:38:55.742Z - Released in clued v1.2.95 on 2026-12-28. That release was made by scripts/release-bump.sh itself, in the run of this story's merge: it fetched main, planned v1.2.95, committed the bump and pushed it (38c91c33..cf7e02e2).
