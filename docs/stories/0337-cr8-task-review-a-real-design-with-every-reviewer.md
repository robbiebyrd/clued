---
id: 0337-cr8
title: Review a real design with every reviewer
purpose: The findings are worth the user's time, and nothing is captured.
type: task
status: in_progress
priority: "3"
effort: M
created: "2026-12-27T20:20:48.662Z"
updated: "2026-12-28T14:50:33.584Z"
started: "2026-12-27T21:55:47.273Z"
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
    status: in_progress
  "2":
    status: in_progress
  "3":
    status: complete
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
- [x] [MANUAL] No review run appears as a captured session

## Files

- `mind-palace/planreview/prompt.md`

## Work Log

### 2026-12-27T21:56:00.144Z - Two real reviews of design 0043-r7l from Claude Code, with the binary of feat/0069-plan-review, by codex and claude at the same time. Round 1 (27,920 bytes sent, nothing masked): codex gpt-6.3-astra 17.4 s, 19,424 tokens in and 609 out, estimate 0.18 USD; claude claude-opus-5-6 61.2 s, 8 in, 100,195 read from the cache, 69,799 written to it, 7,307 out, estimate 0.52 USD; the command took 62 s. Both said needs_changes: 3 and 6 findings, 2 blockers. Round 2 after the fixes (31,062 bytes): codex 16.5 s, 20,137 in and 547 out, 0.18 USD; claude 48.0 s, 10 in, 152,380 cache read, 52,950 cache write, 5,426 out, 0.40 USD; 49 s; needs_changes, 3 and 5 findings. A third run with codex alone and a focus took 19.8 s, 0.18 USD. The estimates come from the price table, the runs used the logins. Judged: none of the findings was noise, so prompt.md stays. Fixed from them: Codex could read every file of the user's (now a permission profile, tried before each review); a nested or unclosed private span was sent in part (now the send stops); the design text on plan types, the retry and the state of a draft. Left for the user as open questions of the design: the text alone as the default for a CLI reviewer, a send bound to its dry run, an expected updated for plan_update. No run was captured: no session has the review's folder, and no Codex session was active. Not done: openai, anthropic and gemini (no key on this machine), and any run from Codex.

### 2026-12-28T14:50:33.584Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
