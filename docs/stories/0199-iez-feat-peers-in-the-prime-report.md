---
id: 0199-iez
title: PEERS in the prime report, if fast enough
purpose: Warn at session start that another agent is active in the repository, if the peers source is fast enough over Clued Cloud.
type: feat
status: complete
priority: "4"
created: "2026-12-19T01:08:22.347Z"
updated: "2026-12-21T16:40:02.920Z"
started: "2026-12-21T16:39:59.564Z"
completed: "2026-12-21T16:40:02.920Z"
tags:
  - context
  - peers
  - prime
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  specs:
    - docs/plans/0028-yf9-dsgn-peers-budget-and-impact-context-reports.md
  stories:
    - ["0196-cca", "depends"]
  plans:
    - ["0029-8t0", "included", ["5.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# PEERS in the prime report, if fast enough

## Problem Statement

The `peers` warning matters most when an agent starts, but it reaches the agent only if someone renders the template. The prime report runs at every SessionStart within a per-source budget, so `peers` can join it only if it is fast enough over a clued server.

## Steps

### 1: Measure

Collect `peers` 50 times against Clued Cloud, on a release that serves the `agent_id` projection, and record the 50th and 95th percentile in the work log.

### 2: Decide

If the 95th percentile is 300 ms or more, stop here and record the numbers and the decision; mark the remaining steps not applicable.

### 3: PEERS section

Write failing prime tests: a peer gives `=== PEERS ===` after SESSION, one line per peer with up to 3 files and an overlap mark; no peer gives no section; past the 500 ms source budget, there is no section and no sentinel. Then implement it.

### 4: Run

`go test -race ./collect/... ./plugin/`.

## Acceptance Criteria

- [x] [MANUAL] The work log records the 50th and 95th percentile of the peers collection over Clued Cloud and the decision
- [~] VERIFY: If included, prime shows PEERS only with a peer and never a sentinel for it; `go test -race ./collect/... ./plugin/` passes
- [x] [MANUAL] Once a release with the agent_id projection (story 0193) is on Clued Cloud, a real render of `peers` while a subagent edits in a worktree lists that subagent with its files (moved from 0196-cca)

## Files

- `mind-palace/collect/prime/prime.go` - PEERS section
- `mind-palace/collect/ctxtmpl/builtin/prime/105-peers.tmpl` - new: PEERS section, between SESSION (100) and MEMORY (110)
- `mind-palace/collect/ctxtmpl/builtin/prime/main.tmpl` - its description names PEERS (the parts are joined in file order)
- `mind-palace/collect/prime/prime_test.go` - tests

## Work Log

### 2026-12-21T16:30:51.291Z - Measured 50 renders of peers against Clued Cloud v0.2.29 (clued v1.2.43): p50 316 ms, p95 1003 ms (min 220, max 1049); a bare start of the binary is 38 ms. Over the 300 ms p95 bar, so PEERS stays out of the prime report (recorded in plan 0029-8t0 section 5.1); criterion 2 does not apply. Criterion 3 (a render while a subagent edits in a worktree) is still to do.

### 2026-12-21T16:39:37.410Z - Live check on 1.2.44: while subagent ab4bc83f edited ~/clued-wt-codex/peer-check.txt, 'mind-palace context render peers' in ~/clued (1.1 s) listed 'working 7c25eee7/ab4bc83f general-purpose ... edited: ~/clued-wt-codex/peer-check.txt'.
