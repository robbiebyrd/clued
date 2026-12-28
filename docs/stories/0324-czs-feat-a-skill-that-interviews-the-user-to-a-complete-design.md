---
id: 0324-czs
title: A skill that interviews the user to a complete design
purpose: An idea becomes a design without retyping what clued already knows.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-27T20:20:12.592Z"
updated: "2026-12-28T14:34:59.714Z"
started: "2026-12-27T20:31:51.349Z"
completed: "2026-12-27T20:54:03.833Z"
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
      - mind-palace/plugin/brainstorm_skill_test.go
      - mind-palace/plugin/skills_test.go
      - skills/clued-brainstorm/SKILL.md
  plans:
    - ["0068-a00", "included", ["1.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
---

# A skill that interviews the user to a complete design

## Problem Statement

clued has a place for designs and no help in writing one.

**Impact:** Designs are left out, or written from an interview that asks again for what memory, plans and transcripts hold.

## Steps

### 1: Tests first

The checklist covers the design schema, the skill names only tools that are served, and the skill is on the required list.

### 2: Gather and confirm

Read the session, memory, plans, stories, links and code, then show what is known with its source.

### 3: Interview

One question at a time from the readiness checklist, until its end test holds or the user says enough.

### 4: Save

A `drft` plan from the start, updated after each decision, made `dsgn` at the end.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin`
- [x] The skill states the end test: no required topic open, and no assumption left whose reversal would change a decision
- [x] Every tool it names has a command-line fallback

## Files

- `mind-palace/plugin/brainstorm_skill_test.go`
- `mind-palace/plugin/skills_test.go`
- `skills/clued-brainstorm/SKILL.md`

## Work Log

### 2026-12-27T20:46:28.668Z - Steps 1 and 2 (logged again by the lead: the first entry was written while the server refused calls and reached only the file): the failing tests are written (brainstorm_skill_test.go). Found: plan_validate checks only front matter, progress and links, and plan_setType accepts a dsgn plan without its required parts, so the skill checks the sections itself; plan_update reads the plan just before it writes, so a second session's edit is overwritten rather than reported as a conflict, and the skill compares 'updated' before each update.

### 2026-12-27T20:54:01.353Z - Reviewed by the lead and committed on the local branch feat/0324-brainstorm-skill (not pushed). The agent's run of go test ./plugin passed; in the lead's run under load TestCodexSessionStartReplacesTheDaemonOfAnOlderDevBuild timed out once and passed when run again, and the brainstorm, skills and docs tests pass. Beyond the plan: a third test checks that every tool the skill names has a fallback row and that each command and flag exists; one row for the skill was added to docs/agents/using-clued.md because a docs test needs it. code_context has no command, so its fallback is a plain file search.

### 2026-12-28T14:34:59.713Z - The work is on pull request 201 (branch feat/0324-brainstorm-skill, with main merged in); format, vet, build and the race suite passed on it before the push.
