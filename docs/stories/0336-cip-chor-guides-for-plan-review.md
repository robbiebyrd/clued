---
id: 0336-cip
title: Guides for plan review
purpose: People know what is sent where before they send it.
type: chor
status: pending
priority: "3"
effort: S
created: "2026-12-27T20:20:45.625Z"
updated: "2026-12-27T20:20:45.625Z"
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
      - docs/agents/using-clued.md
      - docs/agents/working-on-clued.md
      - docs/plans-and-stories.md
      - mind-palace/README.md
  stories:
    - ["0331-5jm", "depends"]
    - ["0332-5yf", "depends"]
    - ["0333-1k8", "depends"]
  plans:
    - ["0069-8a8", "included", ["6.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Guides for plan review

## Problem Statement

The commands and their effects on privacy are only in PROTOCOL.md.

**Impact:** Users send a design without knowing who receives it.

## Steps

### 1: For people

Reviewers, what each receives, keys, cost.

### 2: For agents

The command and its rules.

### 3: For contributors

The package map and how to add a reviewer.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./plugin`
- [ ] The guide says for each reviewer which company receives the text and whether it can read the repository

## Files

- `docs/agents/using-clued.md`
- `docs/agents/working-on-clued.md`
- `docs/plans-and-stories.md`
- `mind-palace/README.md`

## Work Log
