---
id: 0251-kml
title: Clued Cloud wraps its session store with the agent_event decorator
purpose: Give events stored by Clued Cloud their projection at insert.
type: task
status: pending
priority: "2"
effort: S
created: "2026-12-22T16:27:43.027Z"
updated: "2026-12-22T23:06:01.337Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-11
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 16
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0245-pyq", "depends"]
    - ["0252-cr2", "depends"]
  plans:
    - ["0037-krm", "included", ["6.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Clued Cloud wraps its session store with the agent_event decorator

## Problem Statement

Clued Cloud does not open its store through `capturing()`: it builds its own chain in `cloud/events.go`. A pin bump alone would leave its events without `agent_event`.

The full task, with interfaces, test names and exact values, is section 6.1 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Read `clued-cloud/CLAUDE.md`

Follow its branch, test and release rules.

### 2: Failing test

`TestCloudStoreProjectsHookEvents`.

### 3: Wrap and bump

`agentstore.Wrap(redact(capture(sessionevents(base))), adapters.Default())`; pin `mind-palace` to the release that ships plan 0037-krm.

## Acceptance Criteria

- [ ] [MANUAL] Clued Cloud's own test suite passes with the new pin
- [ ] [MANUAL] A hook event sent to the deployed Clued Cloud is stored with `agent_event`

## Work Log

### 2026-12-22T23:06:01.337Z - Interface note from plan 2's fix wave (commit f0c96a7): agentstore.Filler's Log func(string) field is replaced by Logger *slog.Logger (Info for the first pass's completion, Warn for a failed pass, Debug for later empty passes); Clued Cloud's wiring must set Logger.
