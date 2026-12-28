---
id: 0326-abs
title: Try the brainstorming skill in Claude Code and Codex
purpose: The skill is judged by the designs it produces.
type: task
status: archived
priority: "3"
effort: M
created: "2026-12-27T20:20:17.739Z"
updated: "2026-12-28T16:39:23.473Z"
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
      - skills/clued-brainstorm/SKILL.md
  stories:
    - ["0324-czs", "depends"]
  plans:
    - ["0068-a00", "included", ["3.1"]]
progress:
  "1":
    status: rejected
  "2":
    status: rejected
---

# Try the brainstorming skill in Claude Code and Codex

## Problem Statement

Tests check the skill's text, not the interviews it leads.

**Impact:** A skill that asks too much or stops too early would ship unnoticed.

## Steps

### 1: Run three interviews in each agent

A new idea, an idea with history, and one stopped early and continued in a new session.

### 2: Correct the skill

Turn each needless question and each gap into a change.

## Acceptance Criteria


## Files

- `skills/clued-brainstorm/SKILL.md`

## Work Log

### 2026-12-27T21:57:07.287Z - Not run in the session that built the skill: the interviews need a person in Claude Code and in Codex, and each creates a plan in the shared project. The skill is on feat/0324-brainstorm-skill, and with the review step on feat/0069-plan-review.

### 2026-12-28T16:27:40.699Z - 2026-12-28: Robbie decided in the question dialog to move the interviews to 0285-bbw and to close this story. Nothing is dropped: the three checks are criteria of 0285-bbw now, linked to plan 0068-a00, section 3.1. This story is closed as rejected only because it is not carried out as a story of its own.
