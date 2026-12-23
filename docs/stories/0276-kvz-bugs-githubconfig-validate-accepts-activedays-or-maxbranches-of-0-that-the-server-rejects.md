---
id: 0276-kvz
title: GitHubConfig.validate accepts activeDays or maxBranches of 0 that the server rejects
purpose: The client-side check of `github.activeDays` and `github.maxBranches` agrees with the server's.
type: bugs
status: complete
priority: "4"
effort: XS
created: "2026-12-23T04:23:19.781Z"
updated: "2026-12-23T07:27:04.970Z"
started: "2026-12-23T06:53:08.941Z"
completed: "2026-12-23T07:27:04.970Z"
tags:
  - config
  - github
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/116
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# GitHubConfig.validate accepts activeDays or maxBranches of 0 that the server rejects

## Problem Statement

`mind-palace/config/config.go:125-130` (`GitHubConfig.validate`) rejects a negative `activeDays` or `maxBranches` with an error that says the value "must be positive", but lets an explicit `0` through. The server's `ghsync.ParseRepoConfig` (`server/ghsync/policy.go:145`) rejects `<= 0`. Found by the verification of `docs/github-app.md` (story 0271-i33).

**Impact:** A `mind-palace.config.yaml` with `github.activeDays: 0` validates locally and is refused by the server at sync time, with no local hint.

## Steps

### 1: Reproduce

A test in `config/` that validates a config with `github.maxBranches: 0` and expects an error fails today.

### 2: Reject zero

Check `<= 0` in `GitHubConfig.validate`, matching the error text that already says positive.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go test ./config/...
- [x] [MANUAL] `GitHubConfig.validate` and `ghsync.ParseRepoConfig` reject the same values for `activeDays` and `maxBranches`

## Work Log

### 2026-12-23T07:21:46.526Z - Implemented, reviewed and the findings fixed; PR #116 open.

### 2026-12-23T07:27:03.410Z - Merged to main in PR #116.
