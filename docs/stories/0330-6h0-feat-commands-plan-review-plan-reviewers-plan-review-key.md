---
id: 0330-6h0
title: 'Commands: plan review, plan reviewers, plan review-key'
purpose: Any agent that can run a command can ask for a review.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-27T20:20:27.306Z"
updated: "2026-12-27T20:20:27.306Z"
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
      - mind-palace/cli/cli.go
      - mind-palace/cli/plan_review.go
      - mind-palace/cli/plan_review_test.go
      - mind-palace/go.mod
  stories:
    - ["0328-4wx", "depends"]
    - ["0329-chv", "depends"]
  plans:
    - ["0069-8a8", "included", ["2.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Commands: plan review, plan reviewers, plan review-key

## Problem Statement

The core has no entrypoint, and the MCP tool budget has no room for one.

**Impact:** The skill could not start a review.

## Steps

### 1: Tests first

Arguments, dry run, exit codes, key entry.

### 2: Implement

The three commands on the plan group.

### 3: PROTOCOL.md

Commands, result and exit codes, in the same commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./cli -run PlanReview`
- [ ] VERIFY: `cd mind-palace && go test ./plugin -run TestCodexPluginToolBudget`
- [ ] `--dry-run` and `plan reviewers` contact nobody
- [ ] A key can not be given as an argument

## Files

- `PROTOCOL.md`
- `mind-palace/cli/cli.go`
- `mind-palace/cli/plan_review.go`
- `mind-palace/cli/plan_review_test.go`
- `mind-palace/go.mod`

## Work Log
