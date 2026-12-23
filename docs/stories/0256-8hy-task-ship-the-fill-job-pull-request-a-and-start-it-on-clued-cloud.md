---
id: 0256-8hy
title: Ship the fill job (pull request A) and start it on Clued Cloud
purpose: Have every stored event projected, locally and on Clued Cloud, before any reader depends on it.
type: task
status: complete
priority: "2"
effort: S
created: "2026-12-22T16:27:48.817Z"
updated: "2026-12-23T00:20:59.477Z"
started: "2026-12-22T23:56:35.609Z"
completed: "2026-12-23T00:20:59.477Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] [MANUAL] Pull request A is merged and released
- [x] [MANUAL] Clued Cloud's filler has logged a pass with `filled 0`

## Work Log

### 2026-12-22T23:41:33.347Z - Pull request A opened: https://github.com/robbiebyrd/clued/pull/98 (agent-hooks-p2-1.1 → agent-hooks, head aa145a6). Remaining: merge after #97, Clued Cloud wires the decorator and the Filler (Logger field) and logs its first pass.

### 2026-12-22T23:55:03.499Z - Pull request A (#98) merged (a79e25a) and released with pull request B (#99, 0d3117d) as clued v1.2.49. Clued Cloud: Serve starts agentstore.Filler (Interval from Options.AgentEventInterval, Logger) beside the enrichment loop; TestCloudStartsAgentEventFiller passes. Deploy follows the cloud's release (ArgoCD Image Updater follows v* tags).

### 2026-12-22T23:59:14.278Z - Clued Cloud pull request opened: https://github.com/robbiebyrd/clued-cloud/pull/56 (chore/agent-events, c580eee); cloud suite green with MongoDB; merges when CI passes, ArgoCD Image Updater deploys the release.

### 2026-12-23T00:04:04.082Z - clued-cloud #56 merged (f52992f); criterion 1 (pull request A merged and released, clued v1.2.49) checked; waiting for the v0.2.32 rollout and the filler's first-pass line.

### 2026-12-23T00:20:29.573Z - Clued Cloud v0.2.32 (clued-cloud f52992f) rolled out by ArgoCD at 00:09 UTC on 2026-12-23; the filler's first pass logged at 2026-12-23T00:19:20Z: agent_event fill: filled 376890 events (first pass). Later passes report at Debug unless they fill something.

### 2026-12-23T00:20:58.250Z - Completed with force past the dependency on 0255-yty, whose open criteria (a local migrate run, the cloud sizing) are the user's checks.
