---
id: 0343-9tu
title: A time limit per reviewer, Gemini prices, and no gemini-cli name
purpose: Gemini gets the time Google advises, and a review by it shows its cost.
type: impr
status: in_progress
priority: "3"
effort: S
created: "2026-12-28T14:47:17.493Z"
updated: "2026-12-28T14:47:58.500Z"
started: "2026-12-28T14:47:58.500Z"
tags:
  - plans
  - review
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/reviewers.go
      - mind-palace/planreview/gemini.go
      - mind-palace/planreview/settings.go
      - mind-palace/cli/plan_review.go
      - PROTOCOL.md
  stories:
    - ["0334-dwh", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.5"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
---

# A time limit per reviewer, Gemini prices, and no gemini-cli name

## Problem Statement

Every reviewer has the same 5 minutes, no command shows the limit, the price table has no Gemini model, and `gemini-cli` is a name kept for a reviewer that will not be built.

**Impact:** A hard prompt can time out on Gemini, a Gemini review shows no cost, and the reserved name promises what the user dropped on 2026-12-28.

## Steps

### 1: A time limit per reviewer

15 minutes for the Gemini API and 5 for the others, unless `--timeout` or `planReview.timeoutSeconds` says otherwise.

### 2: plan reviewers shows it

The limit that applies to each reviewer.

### 3: Gemini prices

From Google's price page, with the day it was read; a model without a published price shows no cost.

### 4: No gemini-cli

The name is no longer kept, in code, tests, protocol and guides.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview ./cli`
- [ ] [MANUAL] `plan reviewers` shows the time limit of each reviewer
- [ ] [MANUAL] A Gemini review shows a cost for a model with a published price

## Files

- `mind-palace/planreview/reviewers.go`
- `mind-palace/planreview/gemini.go`
- `mind-palace/planreview/settings.go`
- `mind-palace/cli/plan_review.go`
- `PROTOCOL.md`

## Work Log
