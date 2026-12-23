---
id: 0302-uoj
title: Usage report rounds the cost of a group once
purpose: The cost of a session or day with several models is the rounded sum, not a sum of rounded parts
type: bugs
status: complete
priority: "4"
created: "2026-12-23T17:15:03.868Z"
updated: "2026-12-23T17:29:50.506Z"
started: "2026-12-23T17:19:57.156Z"
completed: "2026-12-23T17:29:50.506Z"
tags:
  - usage
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    Pull request: https://github.com/robbiebyrd/clued/pull/137
progress:
  "1":
    status: complete
---

# Usage report rounds the cost of a group once

## Problem Statement

The `usage` report adds up the rounded costs of a group's models, while its total is rounded once. A session or day with several models can be about 0.0001 USD off.

**Impact:** Small, but the groups need not add up to the total. It affects every agent. One reference value of the Claude Code goldens changes (0.0447 to 0.0448).

## Steps

### 1: Round once

Add up exact costs and round when the value is shown, with a test that fails before.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/query ./session/transcriptgolden`: a group with several models has the rounded exact sum; only that one reference value changes
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T17:26:29.917Z - 2026-12-23: in https://github.com/robbiebyrd/clued/pull/137. Everything else reads the cost from the finished report, where it is still rounded.

### 2026-12-23T17:29:47.374Z - Merged in PR #137 (2026-12-23). The full race suite passes; one reference value changed, as described.
