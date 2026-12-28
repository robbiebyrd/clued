---
id: 0351-2hr
title: A plan review that outlasts the agent's shell loses the reviews that had finished
purpose: A review that finished is kept when the command is cut short.
type: impr
status: pending
priority: "4"
effort: M
created: "2026-12-28T15:59:02.551Z"
updated: "2026-12-28T15:59:02.551Z"
tags:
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
      - mind-palace/planreview/planreview.go
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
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

# A plan review that outlasts the agent's shell loses the reviews that had finished

## Problem Statement

`plan review` prints one result when its slowest reviewer has ended. The Gemini API has 15 minutes; an agent's shell often allows 10 in the foreground. The skill tells the agent to raise its shell's limit or to run the command in the background, which not every agent can do. Named by claude in the real review of design 0043-r7l on 2026-12-28.

**Impact:** When the shell ends the command, the reviews that had finished, and were paid for, are lost with the one that was still running.

## Steps

### 1: Decide

A result file per run that each review is written to as it finishes, with a way to read a run; or a cap on the whole run below the shortest shell limit, with the results so far.

### 2: Tests first

A run that is ended from outside while one reviewer still runs leaves the finished reviews readable, masked as the result is.

### 3: Build

In `planreview` and the command. What is written is the masked review, never the prompt or a key, and the file is removed when it has been read or after a time.

### 4: Skill and protocol

The skill reads the results of a run that was cut short; PROTOCOL.md has the new entrypoint.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview ./cli ./plugin`
- [ ] VERIFY: A test shows that after a run is ended from outside, the reviews that had finished can still be read

## Files

- `mind-palace/planreview/planreview.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`

## Work Log
