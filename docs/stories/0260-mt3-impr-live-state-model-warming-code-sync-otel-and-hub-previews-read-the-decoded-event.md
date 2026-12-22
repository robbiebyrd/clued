---
id: 0260-mt3
title: Live state, model, warming, code sync, OTel and hub previews read the decoded event
purpose: Make the remaining Go readers of hook events work for any agent.
type: impr
status: complete
priority: "2"
effort: L
created: "2026-12-22T16:27:53.591Z"
updated: "2026-12-22T21:38:59.974Z"
started: "2026-12-22T21:21:46.512Z"
completed: "2026-12-22T21:38:59.974Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-2
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 19
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0253-g1t", "depends"]
    - ["0220-52i", "included"]
  plans:
    - ["0038-vw4", "included", ["3.4"]]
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

# Live state, model, warming, code sync, OTel and hub previews read the decoded event

## Problem Statement

`livestate.StateOf`, `modeltrack.EventModel`, `session.WarmRoot`, the daemon's SessionEnd trigger, `otel.Build`, `sessionevents/hook.go` and `codeSyncRequest` all switch on Claude Code event and tool names.

The full task, with interfaces, test names and exact values, is section 3.4 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Convert each package's tests

Events built through the Claude Code adapter's fixtures with today's expected outputs, plus one Codex case per package.

### 2: Implement

Signatures as plan 0038-vw4 section 3.4 gives them; `ingest.Service.Handle` decodes each incoming event once.

### 3: Check the OTel export's budget

Time `otel.Build` on a 5 000-event session; record it if the 2 s budget is at risk.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./cli/`

## Work Log

### 2026-12-22T21:21:47.070Z - Started (force) in worktree clued-wt-hooks-p2b off 5ea0de7, concurrent with 2.2; depends on 1.1 only.

### 2026-12-22T21:38:58.803Z - Task 3.4 implemented 62b5a5c, fix round 6bce25d (Codex prompt warmed in local mode from the decoded event's cwd; CwdChanged without new_cwd warms nothing), reviewed clean; merged with the fill head as 319b1d2. Criterion 1 ran with the Mongo suites on 127.0.0.1:27018 on 319b1d2: all ok. Six Minors deferred to plan 2's final review.
