---
id: 0344-afd
title: An update of a plan refuses a write that names an older updated
purpose: Two sessions on one machine can not overwrite each other's draft.
type: feat
status: in_progress
priority: "2"
effort: M
created: "2026-12-28T14:47:18.865Z"
updated: "2026-12-28T14:47:59.765Z"
started: "2026-12-28T14:47:59.765Z"
tags:
  - plans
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
      - mind-palace/service/
      - mind-palace/cli/
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
  plans:
    - ["0069-8a8", "included", ["7.6"]]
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

# An update of a plan refuses a write that names an older updated

## Problem Statement

`plan_update` does not check that the plan is unchanged since the caller read it. Only a shared project refuses the second write.

**Impact:** The brainstorming skill keeps a draft over a long interview and compares `updated` by itself, which narrows the gap without closing it.

## Steps

### 1: Tests first

An update that names the plan's current `updated` goes through; an older one is refused as a conflict and changes nothing; none behaves as today. Two updates at the same moment can not both pass.

### 2: The service

The rule lives in `service/`; the command and the MCP tool only pass the value on.

### 3: Within the budget

`TestCodexPluginToolBudget` passes; 472 bytes were left.

### 4: The skill and the protocol

The skill passes the `updated` it read; PROTOCOL.md in the same commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./service ./cli ./plugin`
- [ ] [MANUAL] A stale update changes nothing and is refused as a conflict
- [ ] [MANUAL] `TestCodexPluginToolBudget` passes

## Files

- `mind-palace/service/`
- `mind-palace/cli/`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`

## Work Log
