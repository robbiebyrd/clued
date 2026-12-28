---
id: 0340-3o4
title: Codex is started without its confinement only by an explicit choice
purpose: A machine where the confinement can not be shown is told so, and the user decides.
type: feat
status: in_progress
priority: "3"
effort: M
created: "2026-12-28T14:47:13.099Z"
updated: "2026-12-28T14:47:55.971Z"
started: "2026-12-28T14:47:55.971Z"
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
      - mind-palace/planreview/codex.go
      - mind-palace/planreview/reviewers.go
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
  stories:
    - ["0331-5jm", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.2"]]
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

# Codex is started without its confinement only by an explicit choice

## Problem Statement

Where the try of Codex's permission profile fails, Codex does not review at all, and `plan reviewers` still calls it ready. The try ran on Linux only.

**Impact:** On macOS and Windows Codex may be unusable as a reviewer without a reason shown beforehand. The user decided on 2026-12-28 for an explicit choice per run.

## Steps

### 1: Tests first

`plan reviewers` runs the try and reports `not_confined` with what to do. Without the flag Codex is not started there; with it, Codex starts with `--sandbox read-only` and the result carries a warning. Where the try holds, the flag changes nothing.

### 2: The flag

`plan review --unconfined`, for one run; no setting and no variable turns it on.

### 3: The skill

Never passes the flag by itself. When Codex is `not_confined` it says what that means and asks.

### 4: Guides and protocol

The new availability and the warning, in the same commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview ./cli`
- [ ] [MANUAL] `plan reviewers` reports Codex as `not_confined` where the try fails
- [ ] [MANUAL] No setting or variable turns `--unconfined` on

## Files

- `mind-palace/planreview/codex.go`
- `mind-palace/planreview/reviewers.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`

## Work Log
