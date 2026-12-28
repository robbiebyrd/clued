---
id: 0325-6pk
title: Guides for the brainstorming skill
purpose: People and agents find the skill.
type: chor
status: complete
priority: "3"
effort: S
created: "2026-12-27T20:20:15.214Z"
updated: "2026-12-28T14:35:01.040Z"
started: "2026-12-27T20:54:19.024Z"
completed: "2026-12-27T21:10:36.286Z"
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
    status: complete
  "2":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test ./plugin`
- [x] Each page that lists the skills lists `clued-brainstorm`

## Files

- `README.md`
- `docs/agents/using-clued.md`
- `docs/agents/working-on-clued.md`
- `docs/other-agents.md`
- `docs/plans-and-stories.md`
- `skills/plan-storage/SKILL.md`

## Work Log

### 2026-12-27T21:01:36.256Z - plan-storage, README, plans-and-stories, other-agents, plugin, using-clued and working-on-clued now name clued-brainstorm; go test ./plugin passes. Not committed.

### 2026-12-27T21:10:29.135Z - Reviewed by the lead and committed as c2f4839f on the local branch feat/0324-brainstorm-skill (not pushed). The whole go test ./plugin passes there (173 s). Added by the lead: the skill says that Codex must give session_links the session_id, with a fallback row for find_sessions, since the guide for Codex already said so. Also listed: docs/plugin.md, which the plan's file list leaves out, and clued-link, which that page had missed.

### 2026-12-28T14:35:01.040Z - The work is on pull request 201 (branch feat/0324-brainstorm-skill, with main merged in).
