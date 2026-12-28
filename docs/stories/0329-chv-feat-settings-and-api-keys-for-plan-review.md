---
id: 0329-chv
title: Settings and API keys for plan review
purpose: Keys and models are the user's own and stay on the machine.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-27T20:20:24.605Z"
updated: "2026-12-28T14:50:29.776Z"
started: "2026-12-27T20:31:59.009Z"
completed: "2026-12-27T20:48:49.628Z"
tags:
  - plans
  - review
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - PROTOCOL.md
      - docs/session-capture.md
      - mind-palace/session/config.go
      - mind-palace/session/config_test.go
  plans:
    - ["0069-8a8", "included", ["2.2"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Settings and API keys for plan review

## Problem Statement

There is no place for reviewer models and provider keys.

**Impact:** Users of a desktop app without shell variables could not use an API reviewer.

## Steps

### 1: Tests first

Precedence, file mode, and that neither a repository nor a server can set them.

### 2: planReview

The config key with reviewers, models, timeout and keys.

### 3: PROTOCOL.md

The key and its variables.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session`
- [x] No command that prints the configuration prints a key
- [x] `mind-palace.config.yaml` and `session config-pull` can not set any of it

## Files

- `PROTOCOL.md`
- `docs/session-capture.md`
- `mind-palace/session/config.go`
- `mind-palace/session/config_test.go`

## Work Log

### 2026-12-27T20:47:41.509Z - Plan step 2.2 done in the worktree (uncommitted): planReview in session.Config, Key, SetPlanReviewKey/RemovePlanReviewKey, tests, PROTOCOL.md and docs/session-capture.md. Found: the clued-setup skill rewrites config.json from a fixed list of keys that lacks planReview, so running it again drops stored API keys; left for the lead to decide.

### 2026-12-27T20:48:46.448Z - Reviewed by the lead and committed on the local branch feat/0329-plan-review-settings (not pushed). Checked again: gofmt, go vet (also GOOS=windows), go test -race ./session ./config and the new cli tests pass. Found for the commands story: /clued-setup rewrites config.json from a fixed list of keys and would drop planReview, so skills/clued-setup/SKILL.md must keep it before review-key set ships. A planReview block in mind-palace.config.yaml is refused as an unknown key rather than ignored.

### 2026-12-28T14:50:29.776Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
