---
id: 0345-r7a
title: plan_validate and plan_setType do not notice a design that lacks a required part
purpose: A design that is called complete is complete.
type: bugs
status: pending
priority: "3"
effort: S
created: "2026-12-28T14:47:20.156Z"
updated: "2026-12-28T14:47:20.156Z"
tags:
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
      - mind-palace/service/
      - mind-palace/kind/
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# plan_validate and plan_setType do not notice a design that lacks a required part

## Problem Statement

A `dsgn` plan requires decisions, components, testing and scope, but neither `plan_validate` nor `plan_setType` notices when one is missing.

**Impact:** The brainstorming skill checks the parts by itself before it sets the type; any other caller can turn an incomplete draft into a design.

## Steps

### 1: Reproduce

A failing test: a draft without one required part validates, and its type can be set to dsgn.

### 2: Validate by type

Validation names the missing part of the plan's type.

### 3: Set the type

`plan_setType` refuses dsgn for a plan that lacks a part, and names it.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./service ./kind`
- [ ] [MANUAL] A design without decisions, components, testing or scope fails validation, and the message names the part

## Files

- `mind-palace/service/`
- `mind-palace/kind/`

## Work Log
