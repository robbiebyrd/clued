---
id: 0388-j0m
title: A layer between the config file and the environment, and the cloudContext switch
purpose: The cloud's values can sit over `config.json` and under the environment variables, and a member can keep the cloud's texts out of their sessions.
type: feat
status: pending
priority: "3"
effort: S
created: "2027-01-01T04:50:41.026Z"
updated: "2027-01-01T04:50:41.026Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 2
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/config.go
      - mind-palace/session/config_test.go
      - PROTOCOL.md
      - docs/session-capture.md
  plans:
    - ["0072-bp4", "included", ["1.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# A layer between the config file and the environment, and the cloudContext switch

## Problem Statement

`session.LoadConfig` reads the file and then the environment in one piece, so nothing can be laid between the two. The design's order needs exactly that place, and it needs a key, `cloudContext`, that switches the guidance and the notes off.

**Impact:** The overlay has nowhere to go, and an environment variable could not override a value from the cloud.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 1.2, Step 1.

### 2: Implement

`LoadConfigWith`, `Config.CloudContext`, `CLUED_CLOUD_CONTEXT` and `CloudContextEnabled` in `mind-palace/session/config.go`; `LoadConfig` becomes `LoadConfigWith` without a layer.

### 3: PROTOCOL.md and the guide

The key in section 11.1 and a paragraph in `docs/session-capture.md`, in the same commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/`
- [ ] `LoadConfig` gives the same configuration as before: its existing tests pass unchanged
- [ ] A layer's value wins over the file and loses to an environment variable
- [ ] `cloudContext` is on unless the file or `CLUED_CLOUD_CONTEXT` switches it off

## Files

- `mind-palace/session/config.go`
- `mind-palace/session/config_test.go`
- `PROTOCOL.md`
- `docs/session-capture.md`

## Work Log
