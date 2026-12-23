---
id: 0290-spf
title: Golden outputs of every transcript reader on Claude Code lines
purpose: A change to how transcripts are read cannot alter Claude Code output unnoticed.
type: chor
status: complete
priority: "2"
created: "2026-12-23T07:32:01.785Z"
updated: "2026-12-23T09:15:02.192Z"
started: "2026-12-23T07:32:05.256Z"
completed: "2026-12-23T09:15:02.192Z"
tags:
  - session
  - transcripts
  - testing
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/120
  plans:
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Golden outputs of every transcript reader on Claude Code lines

## Problem Statement

41 readers in the module parse Claude Code's transcript lines, each with its own small tests, and no fixture runs the same lines through all of them. A change to the line model could alter the timeline, search, usage or an export without a failing test.

**Issue:** Step 0 of design 0041-he5. It only adds tests of today's behaviour, so it is useful whether or not the design is approved as written.

**Impact:** Without it, moving a reader has no proof that Claude Code output stayed the same.

## Steps

### 1: Synthetic transcript

Write a synthetic Claude Code session (main and subagent file) that holds every line shape the readers know: assistant text, thinking (also empty), tool calls of every named tool, results as string and list, structured toolUseResult of each kind, isMeta, isCompactSummary, compact_boundary, api_error with retry, turn_duration, stop_hook_summary, session metadata lines, queue-operation, summary, api-request-blob with each role, attachments, a raw non-JSON line, a top-level text, a list content, sidechain lines, refusals, exit codes, a synthetic model. Nothing copied from a real session.

### 2: Goldens

Run it through every reader of the table in design 0041-he5 and keep the output: all 16 enrichers, transcript events, timeline, errors, checks, budget report, render (Markdown and HTML), JSONL and zip export, restore, memory extractor, digest, OTel spans, model tracking, session metadata, and the store queries on the memory store and MongoDB. An -update flag rewrites them; times and ids are fixed.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go test -race ./... passes with the goldens, and changing one field name in any listed reader makes a golden fail (sampled for five readers)
- [x] [MANUAL] A table in the test package names each reader of design 0041-he5 and the golden that covers it, or says why none does

## Work Log

### 2026-12-23T09:15:00.530Z - Merged to main in PR #120. The goldens (session/transcriptgolden) keep today's output, these oddities included: copied api-request-blob lines are searched and flagged as errors; plain-string messages count 0 characters; refusals are found by text only; when only the second result of a line failed, find_errors reports it but the timeline and the memory note do not; the memory note's last reply can be a notice Claude Code wrote itself; the Markdown export keeps raw terminal escapes; an OTel span over several models names one of them by map order, and tool span ids depend on the time zone; JSONL import stores a non-JSON line as a plain string while the daemon and backfill store {raw: …}.
