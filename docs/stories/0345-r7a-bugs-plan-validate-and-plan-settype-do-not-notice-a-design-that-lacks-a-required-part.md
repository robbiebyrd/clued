---
id: 0345-r7a
title: plan_validate and plan_setType do not notice a design that lacks a required part
purpose: A design that is called complete is complete.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-28T14:47:20.156Z"
updated: "2026-12-28T17:45:48.724Z"
started: "2026-12-28T16:15:28.628Z"
completed: "2026-12-28T17:09:39.425Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./service ./kind`
- [x] [MANUAL] A design without decisions, components, testing or scope fails validation, and the message names the part

## Files

- `mind-palace/service/`
- `mind-palace/kind/`

## Work Log

### 2026-12-28T16:15:04.920Z - Started on 2026-12-28 by an Opus agent on branch fix/0345-design-required-parts, from main at 1a87126d (clued v1.2.88). The lead reviews, pushes and opens the pull request.

### 2026-12-28T16:49:16.460Z - Built by an Opus agent and reviewed by the lead; commit 80cbf21f on fix/0345-design-required-parts, pull request 208. plan_validate names each part that the plan's type requires and the stored Markdown lacks (/content/design/<part>), and plan_setType, and plan_patchFrontMatter when it sets the type, refuse dsgn for a plan without one (ValidationError, exit 3; force does not override). The required parts are read from the creation schema, and kind maps each to its heading (components is ## Design); a part is there when its heading has text under it. A plan that already is a dsgn stays editable, plan_update does not check the parts, and the GitHub sync still takes a design that lacks one. Limits, stated in PROTOCOL.md: the headings are those of the built-in template, so a project whose own template uses other headings sees its designs fail validation. One older design of this repository, 0021-2yf, has ## Approaches and no ## Decisions and now fails plan validate; it is left as it is. No MCP tool text changed.

### 2026-12-28T17:09:37.703Z - Merged on 2026-12-28 as 2d46250e, pull request 208, after all 19 checks passed. Criteria: go test -race ./service ./kind passed on the agent's machine and in CI. The manual one was done by the lead with a binary built from main: plan validate 0021-2yf, the one older design of this repository without a Decisions part, answers valid false with the problem /content/design/decisions: a dsgn plan needs decisions: no text under the heading ## Decisions.

### 2026-12-28T17:45:48.724Z - Released in clued v1.2.90.
