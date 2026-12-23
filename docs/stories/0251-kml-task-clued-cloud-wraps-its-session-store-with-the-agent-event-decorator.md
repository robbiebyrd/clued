---
id: 0251-kml
title: Clued Cloud wraps its session store with the agent_event decorator
purpose: Give events stored by Clued Cloud their projection at insert.
type: task
status: complete
priority: "2"
effort: S
created: "2026-12-22T16:27:43.027Z"
updated: "2026-12-23T00:20:57.579Z"
started: "2026-12-22T23:56:34.275Z"
completed: "2026-12-23T00:20:57.579Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] [MANUAL] Clued Cloud's own test suite passes with the new pin
- [x] [MANUAL] A hook event sent to the deployed Clued Cloud is stored with `agent_event`

## Work Log

### 2026-12-22T23:06:01.337Z - Interface note from plan 2's fix wave (commit f0c96a7): agentstore.Filler's Log func(string) field is replaced by Logger *slog.Logger (Info for the first pass's completion, Warn for a failed pass, Debug for later empty passes); Clued Cloud's wiring must set Logger.

### 2026-12-22T23:55:02.348Z - Clued Cloud branch chore/agent-events (off main 229b591): mind-palace pinned to clued main 0d3117d (plans 0037 and 0038, released as v1.2.49); the transport's session store is agentstore.Wrap(policySessions(redact(capture(sessionevents(base))))) in cloud/cloud.go; TestCloudStoreProjectsHookEvents (a hook event posted to /api/v1/session/hook-events is stored with agent_event and FileEvents returns its row) passes; full suite running.

### 2026-12-23T00:04:02.851Z - clued-cloud #56 merged (f52992f): the cloud suite passed with the new pin (criterion 1); the deployed check (criterion 2) follows the v0.2.32 rollout.

### 2026-12-23T00:20:57.050Z - Deployed check on Clued Cloud v0.2.32: GET /api/v1/session/capabilities answers agentEvents 1, version v0.2.32; POST /bash-events and /file-events for this session return typed rows for events sent after the rollout (00:20 UTC on 2026-12-23), so events reach the store with agent_event. Completed with force past the dependency on 0252-cr2, whose remaining items are the manual plugin checks.
