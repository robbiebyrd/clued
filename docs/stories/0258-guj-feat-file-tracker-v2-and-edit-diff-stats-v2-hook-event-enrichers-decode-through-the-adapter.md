---
id: 0258-guj
title: file-tracker-v2 and edit-diff-stats-v2; hook-event enrichers decode through the adapter
purpose: Enrich Codex events like Claude Code's, with per-file results.
type: feat
status: complete
priority: "2"
effort: L
created: "2026-12-22T16:27:50.023Z"
updated: "2026-12-22T22:23:34.986Z"
started: "2026-12-22T22:04:10.332Z"
completed: "2026-12-22T22:23:34.986Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-6
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 23
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0257-tub", "depends"]
    - ["0220-52i", "included"]
  plans:
    - ["0038-vw4", "included", ["3.2"]]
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

# file-tracker-v2 and edit-diff-stats-v2; hook-event enrichers decode through the adapter

## Problem Statement

Seven enrichers match Claude Code event and tool names. Two of them store one file per event, which cannot hold a multi-file patch. The enrichment loop marks a non-matching document skipped for good, so enrichers must decode the raw payload, never read the projection, and Codex events skipped before this release need a requeue.

The full task, with interfaces, test names and exact values, is section 3.2 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

v2 on Claude Code events (same language, artifact and counts as today), on a three-file Codex patch, on metadata-only and redacted documents (zero counts, no error), on a document without `agent_event`; Codex shell events for `bash-binaries` and `bash-outcome`; the requeue test.

### 2: The v2 enrichers

Results `{"files": [...]}` as plan 0038-vw4 section 3.2 gives them.

### 3: Remove the old two and their index; move the other five onto `agentstore.Decode`

Same names and result shapes for the five.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/... ./cli/`
- [x] VERIFY: `cd mind-palace && ! ls session/enrichers/file_tracker.go session/enrichers/edit_diff_stats.go 2>/dev/null`

## Work Log

### 2026-12-22T22:23:33.703Z - Task 3.2 implemented 3bfe308, fix round daee063 (one v2 entry per path, FileEvents one row per path of an event; MultiEdit double count fixed), reviewed clean; merged into the readers trunk as 01d1f27. Criterion 1 ran on 01d1f27 with Mongo on 127.0.0.1:27018 (session/..., cli): all ok; criterion 2 (old enrichers removed) checked. Seven minors deferred to the final review.
