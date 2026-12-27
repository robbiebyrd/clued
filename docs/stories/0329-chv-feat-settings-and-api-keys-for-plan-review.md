---
id: 0329-chv
title: Settings and API keys for plan review
purpose: Keys and models are the user's own and stay on the machine.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-27T20:20:24.605Z"
updated: "2026-12-27T20:20:24.605Z"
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
    status: pending
  "2":
    status: pending
  "3":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./session`
- [ ] No command that prints the configuration prints a key
- [ ] `mind-palace.config.yaml` and `session config-pull` can not set any of it

## Files

- `PROTOCOL.md`
- `docs/session-capture.md`
- `mind-palace/session/config.go`
- `mind-palace/session/config_test.go`

## Work Log
