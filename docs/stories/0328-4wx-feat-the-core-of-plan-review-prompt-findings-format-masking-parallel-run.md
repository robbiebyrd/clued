---
id: 0328-4wx
title: 'The core of plan review: prompt, findings format, masking, parallel run'
purpose: Every reviewer gets the same masked text and answers in the same format.
type: feat
status: pending
priority: "3"
effort: L
created: "2026-12-27T20:20:22.495Z"
updated: "2026-12-27T20:20:22.495Z"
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
      - mind-palace/kind/kind.go
      - mind-palace/planreview/findings.schema.json
      - mind-palace/planreview/mask.go
      - mind-palace/planreview/planreview.go
      - mind-palace/planreview/planreview_test.go
      - mind-palace/planreview/prompt.md
  plans:
    - ["0069-8a8", "included", ["2.1"]]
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

# The core of plan review: prompt, findings format, masking, parallel run

## Problem Statement

Nothing in clued asks another model to judge a plan.

**Impact:** The model that wrote a design is the only one that judges it.

## Steps

### 1: Tests first

With fake reviewers: failure, timeout, refusal, invalid answer, masking, order.

### 2: Prompt and schema

Embedded files; a schema that the strict modes of all providers accept.

### 3: Run

Start all reviewers together, keep each result, map errors to a status and a reason.

### 4: Kind flag

`Reviewable`, set for plans.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview ./kind`
- [ ] One failing reviewer never loses the review of another
- [ ] A credential, a `<private>` span and a match of the user's own pattern do not reach a reviewer

## Files

- `mind-palace/kind/kind.go`
- `mind-palace/planreview/findings.schema.json`
- `mind-palace/planreview/mask.go`
- `mind-palace/planreview/planreview.go`
- `mind-palace/planreview/planreview_test.go`
- `mind-palace/planreview/prompt.md`

## Work Log
