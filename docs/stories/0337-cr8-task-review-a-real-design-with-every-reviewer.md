---
id: 0337-cr8
title: Review a real design with every reviewer
purpose: The findings are worth the user's time, and nothing is captured.
type: task
status: pending
priority: "3"
effort: M
created: "2026-12-27T20:20:48.662Z"
updated: "2026-12-27T20:20:48.662Z"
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
      - mind-palace/planreview/prompt.md
  stories:
    - ["0333-1k8", "depends"]
    - ["0334-dwh", "depends"]
  plans:
    - ["0069-8a8", "included", ["6.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Review a real design with every reviewer

## Problem Statement

Tests use fakes, so no provider has answered yet.

**Impact:** A changed API or a prompt that yields noise would ship unnoticed.

## Steps

### 1: Each reviewer once

On plan 0043-r7l, with duration, tokens and cost.

### 2: Across agents

Claude from Codex, and Codex from Claude Code.

### 3: Judge

Change the prompt if most findings are noise.

## Acceptance Criteria

- [ ] [MANUAL] Each reviewer that ships returned a valid review
- [ ] [MANUAL] `claude` and `anthropic` worked from Codex, `codex` and `openai` from Claude Code
- [ ] [MANUAL] No review run appears as a captured session

## Files

- `mind-palace/planreview/prompt.md`

## Work Log
