---
id: 0324-czs
title: A skill that interviews the user to a complete design
purpose: An idea becomes a design without retyping what clued already knows.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-27T20:20:12.592Z"
updated: "2026-12-27T20:20:12.592Z"
tags:
  - skills
  - plans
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
      - mind-palace/plugin/skills_test.go
      - skills/clued-brainstorm/SKILL.md
  plans:
    - ["0068-a00", "included", ["1.1"]]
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

# A skill that interviews the user to a complete design

## Problem Statement

clued has a place for designs and no help in writing one.

**Impact:** Designs are left out, or written from an interview that asks again for what memory, plans and transcripts hold.

## Steps

### 1: Tests first

The checklist covers the design schema, the skill names only tools that are served, and the skill is on the required list.

### 2: Gather and confirm

Read the session, memory, plans, stories, links and code, then show what is known with its source.

### 3: Interview

One question at a time from the readiness checklist, until its end test holds or the user says enough.

### 4: Save

A `drft` plan from the start, updated after each decision, made `dsgn` at the end.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin`
- [ ] The skill states the end test: no required topic open, and no assumption left whose reversal would change a decision
- [ ] Every tool it names has a command-line fallback

## Files

- `mind-palace/plugin/brainstorm_skill_test.go`
- `mind-palace/plugin/skills_test.go`
- `skills/clued-brainstorm/SKILL.md`

## Work Log
