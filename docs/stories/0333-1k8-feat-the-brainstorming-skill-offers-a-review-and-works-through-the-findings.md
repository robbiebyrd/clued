---
id: 0333-1k8
title: The brainstorming skill offers a review and works through the findings
purpose: The second opinion improves the design instead of adding a list to read.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-27T20:20:36.656Z"
updated: "2026-12-27T20:20:36.656Z"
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
      - mind-palace/plugin/brainstorm_skill_test.go
      - skills/clued-brainstorm/SKILL.md
  stories:
    - ["0324-czs", "depends"]
    - ["0330-6h0", "depends"]
  plans:
    - ["0069-8a8", "included", ["4.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# The brainstorming skill offers a review and works through the findings

## Problem Statement

The skill ends at the design.

**Impact:** Users would have to run the command and judge the findings themselves.

## Steps

### 1: Offer

The ready reviewers, one from another company recommended, with what is sent and to whom.

### 2: Work through

Merge, check, fix, and ask only about findings that change a decision.

### 3: Record and repeat

The outcome in the plan; a second round, also with another reviewer.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin`
- [ ] In Codex the skill recommends Claude, in Claude Code it recommends Codex or OpenAI
- [ ] Nothing is sent before the user chose a reviewer

## Files

- `mind-palace/plugin/brainstorm_skill_test.go`
- `skills/clued-brainstorm/SKILL.md`

## Work Log
