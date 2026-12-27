---
id: 0325-6pk
title: Guides for the brainstorming skill
purpose: People and agents find the skill.
type: chor
status: pending
priority: "3"
effort: S
created: "2026-12-27T20:20:15.214Z"
updated: "2026-12-27T20:20:15.214Z"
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
      - README.md
      - docs/agents/using-clued.md
      - docs/agents/working-on-clued.md
      - docs/other-agents.md
      - docs/plans-and-stories.md
      - skills/plan-storage/SKILL.md
  stories:
    - ["0324-czs", "depends"]
  plans:
    - ["0068-a00", "included", ["2.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
---

# Guides for the brainstorming skill

## Problem Statement

The guides and `plan-storage` do not know the skill.

**Impact:** Agents go on using `plan-storage` alone for new designs.

## Steps

### 1: plan-storage

Name `clued-brainstorm` as the way from an idea to a design.

### 2: Guides

README, `plans-and-stories.md`, `other-agents.md`, `using-clued.md`, `working-on-clued.md`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin`
- [ ] Each page that lists the skills lists `clued-brainstorm`

## Files

- `README.md`
- `docs/agents/using-clued.md`
- `docs/agents/working-on-clued.md`
- `docs/other-agents.md`
- `docs/plans-and-stories.md`
- `skills/plan-storage/SKILL.md`

## Work Log
