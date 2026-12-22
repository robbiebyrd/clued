---
id: 0256-8hy
title: Ship the fill job (pull request A) and start it on Clued Cloud
purpose: Have every stored event projected, locally and on Clued Cloud, before any reader depends on it.
type: task
status: pending
priority: "2"
effort: S
created: "2026-12-22T16:27:48.817Z"
updated: "2026-12-22T23:41:33.347Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-4
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 21
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0255-yty", "depends"]
  plans:
    - ["0038-vw4", "included", ["2.3"]]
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

# Ship the fill job (pull request A) and start it on Clued Cloud

## Problem Statement

The readers query only the projection, so the fill must have passed over each store first. Clued Cloud runs its own loops and must start the filler itself.

The full task, with interfaces, test names and exact values, is section 2.3 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Pull request A

Branch `agent-events-fill`, full suite with and without MongoDB, merged and released.

### 2: Clued Cloud

`TestCloudStartsAgentEventFiller`; pin bump; start `agentstore.Filler.Run` beside the enrichment loop; deploy.

### 3: Confirm

The cloud's filler logs a pass with `filled 0`; record the time in the plan.

## Acceptance Criteria

- [ ] [MANUAL] Pull request A is merged and released
- [ ] [MANUAL] Clued Cloud's filler has logged a pass with `filled 0`

## Work Log

### 2026-12-22T23:41:33.347Z - Pull request A opened: https://github.com/robbiebyrd/clued/pull/98 (agent-hooks-p2-1.1 → agent-hooks, head aa145a6). Remaining: merge after #97, Clued Cloud wires the decorator and the Filler (Logger field) and logs its first pass.
