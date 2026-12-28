---
id: 0337-cr8
title: Review a real design with every reviewer
purpose: The findings are worth the user's time, and nothing is captured.
type: task
status: complete
priority: "3"
effort: M
created: "2026-12-27T20:20:48.662Z"
updated: "2026-12-28T16:11:51.365Z"
started: "2026-12-27T21:55:47.273Z"
completed: "2026-12-28T16:03:55.162Z"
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
    status: complete
  "2":
    status: rejected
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

- [x] [MANUAL] No review run appears as a captured session

## Files

- `mind-palace/planreview/prompt.md`

## Work Log

### 2026-12-27T21:56:00.144Z - Two real reviews of design 0043-r7l from Claude Code, with the binary of feat/0069-plan-review, by codex and claude at the same time. Round 1 (27,920 bytes sent, nothing masked): codex gpt-6.3-astra 17.4 s, 19,424 tokens in and 609 out, estimate 0.18 USD; claude claude-opus-5-6 61.2 s, 8 in, 100,195 read from the cache, 69,799 written to it, 7,307 out, estimate 0.52 USD; the command took 62 s. Both said needs_changes: 3 and 6 findings, 2 blockers. Round 2 after the fixes (31,062 bytes): codex 16.5 s, 20,137 in and 547 out, 0.18 USD; claude 48.0 s, 10 in, 152,380 cache read, 52,950 cache write, 5,426 out, 0.40 USD; 49 s; needs_changes, 3 and 5 findings. A third run with codex alone and a focus took 19.8 s, 0.18 USD. The estimates come from the price table, the runs used the logins. Judged: none of the findings was noise, so prompt.md stays. Fixed from them: Codex could read every file of the user's (now a permission profile, tried before each review); a nested or unclosed private span was sent in part (now the send stops); the design text on plan types, the retry and the state of a draft. Left for the user as open questions of the design: the text alone as the default for a CLI reviewer, a send bound to its dry run, an expected updated for plan_update. No run was captured: no session has the review's folder, and no Codex session was active. Not done: openai, anthropic and gemini (no key on this machine), and any run from Codex.

### 2026-12-28T14:50:33.584Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.

### 2026-12-28T15:38:52.888Z - 2026-12-28: the two open manual checks moved to 0285-bbw, as Robbie asked: a valid review by each reviewer (the API reviewers still need a key that the user stores) and the runs across agents (claude and anthropic from Codex, openai from Claude Code).

### 2026-12-28T16:03:48.459Z - Real review of design 0043-r7l on 2026-12-28 from Claude Code, with the program built from 5c7f1c40, the commit that was merged. Dry run: 34,405 bytes, nothing masked. A send with a wrong digest: Conflict, exit 9, nobody contacted. The send with the dry run's digest, 81 s in all: codex gpt-6.3-astra 25 s, 19,011 tokens in and 760 out, estimate 0.18 USD, needs_changes, 4 findings; claude claude-opus-5-6 38 s, 17,311 tokens written to the cache and 4,671 out, estimate 0.18 USD, needs_changes, 7 findings and 2 questions; antigravity gemini-helium-high 78 s, 37,421 tokens in, 20,276 read from the cache and 19,037 out, no cost (not in the price table), needs_changes, 4 findings and 5 questions. No session of a reviewer was captured: only the lead's own session was active, and no Codex session exists. Step 3, the judgement: no noise. Most findings named places where the design's text had not caught up with the decisions of 2026-12-28 (Codex starting in the repository, Antigravity not yet tried, the guarded update), which the design now says. Two findings are real gaps and are stories: the digest binds the text, not who gets it or --unconfined (0350-qn3), and a run that the agent's shell ends loses the finished reviews (0351-2hr). The run also found a bug that is fixed in 5c7f1c40: an Antigravity login whose hourly token ran out showed as not signed in. Step 1 is complete for the three CLI reviewers; the three API reviewers need a key that the user stores and are in 0285-bbw. Step 2 is marked skipped here: codex from Claude Code ran, and claude and anthropic from Codex are in 0285-bbw. Merged on 2026-12-28 as cb4e9260, pull request 202, after all 19 checks passed. The release that follows carries it.

### 2026-12-28T16:11:51.365Z - Released in clued v1.2.88 on 2026-12-28.
