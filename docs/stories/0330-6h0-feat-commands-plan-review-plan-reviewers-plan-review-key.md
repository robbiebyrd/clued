---
id: 0330-6h0
title: 'Commands: plan review, plan reviewers, plan review-key'
purpose: Any agent that can run a command can ask for a review.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-27T20:20:27.306Z"
updated: "2026-12-28T14:50:30.224Z"
started: "2026-12-27T20:51:58.967Z"
completed: "2026-12-27T21:11:31.513Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./cli -run PlanReview`
- [x] VERIFY: `cd mind-palace && go test ./plugin -run TestCodexPluginToolBudget`
- [x] `--dry-run` and `plan reviewers` contact nobody
- [x] A key can not be given as an argument

## Files

- `PROTOCOL.md`
- `mind-palace/cli/cli.go`
- `mind-palace/cli/plan_review.go`
- `mind-palace/cli/plan_review_test.go`
- `mind-palace/go.mod`

## Work Log

### 2026-12-27T21:02:47.344Z - The three commands, their tests and PROTOCOL.md are written. A run without any review prints ok:false with the reviews on stdout and NoReview on stderr, exit 1, and an unreadable plugin config stops a review, because redactPatterns would be lost.

### 2026-12-27T21:11:28.060Z - Reviewed by the lead and committed; on the local branch feat/0069-plan-review as 65892ec9 (not pushed). There a review's cost also prices cache reads and cache writes, and PROTOCOL.md says so. Both verification commands pass on that branch, and the built binary was tried with an empty home: plan reviewers, a dry run of 0043-r7l, a review without a key (exit 1, NoReview) and a plan of type impl (exit 2). Found that way: a plan that names the opening private tag loses the rest of that line when masked, as session/redact does by design, so 0043-r7l was reworded. Open: the plan wrapper binary takes plan review for the top-level review.

### 2026-12-28T14:50:30.224Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
