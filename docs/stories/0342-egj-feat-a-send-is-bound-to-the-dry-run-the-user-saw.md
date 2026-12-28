---
id: 0342-egj
title: A send is bound to the dry run the user saw
purpose: What is sent is what was shown.
type: feat
status: in_progress
priority: "2"
effort: S
created: "2026-12-28T14:47:16.768Z"
updated: "2026-12-28T14:47:56.975Z"
started: "2026-12-28T14:47:56.975Z"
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
      - mind-palace/planreview/planreview.go
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
  stories:
    - ["0330-6h0", "depends"]
    - ["0333-1k8", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.4"]]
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

# A send is bound to the dry run the user saw

## Problem Statement

The skill shows a dry run, the user says yes, and the command reads the plan again. An edit in between is sent unseen.

**Impact:** The user's yes covers a text that may no longer be the one that leaves the machine.

## Steps

### 1: Tests first

The same plan and focus give the same digest; a changed plan, focus or masking rule gives another. With `--expect` and another text no reviewer is contacted and the error quotes no text.

### 2: The digest

Of exactly the text that is sent; in the dry run and in the result.

### 3: The skill

Always passes the dry run's digest in `--expect`.

### 4: Protocol

In the same commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview ./cli`
- [ ] [MANUAL] With `--expect` and a changed text no reviewer is contacted
- [ ] [MANUAL] The skill always passes the dry run's digest

## Files

- `mind-palace/planreview/planreview.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`

## Work Log
