---
id: 0291-y6w
title: Neutral transcript types and the Claude Code adapter
purpose: One function turns a Claude Code transcript line into the neutral record of design 0041-he5.
type: feat
status: complete
priority: "2"
created: "2026-12-23T09:51:05.280Z"
updated: "2026-12-23T14:46:58.236Z"
started: "2026-12-23T09:51:08.814Z"
completed: "2026-12-23T14:46:58.236Z"
tags:
  - agents
  - transcripts
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    'Pull request #124': https://github.com/robbiebyrd/clued/pull/124
  plans:
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Neutral transcript types and the Claude Code adapter

## Problem Statement

Design 0041-he5 has every reader work from a neutral record with ATIF v2.0 names. This is part B of its implementation split: the Go types, `Decode`, the reading helpers and the adapter for Claude Code lines. No reader uses it yet, so nothing changes for users.

**Issue:** The parts that store the record, move the readers and read Codex all build on it.

**Impact:** None of the five open questions of the design changes this part: they are about what is stored, old lines, later corrections, restore and recordings.

## Steps

### 1: Types, Decode and helpers

The neutral record, its stored form, shown role, step text and the clued extension, in a package that imports no agent.

### 2: Claude Code adapter

The mapping table of the design, with golden records for every line kind in the synthetic fixtures of 0290-spf.

### 3: Check against ATIF and today's readers

Decoded events validate against the pinned ATIF v2.0 schema files, and damaged lines never fail or give invalid events.

## Acceptance Criteria

- [x] VERIFY: Every row of the Claude Code mapping in 0041-he5 has a golden record made from a synthetic line
- [x] VERIFY: Every event decoded from the fixtures, given ids and times, passes the pinned ATIF v2.0 schemas
- [x] VERIFY: A fuzz or damage test shows that Decode never panics and never returns an invalid event
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-23T09:51:09.385Z - Started (2026-12-23) before the design is approved, because no open question touches it. Its pull request stays open until the approval.

### 2026-12-23T10:40:35.167Z - Built (2026-12-23) and in a draft pull request until the design is approved. Two reviews gave ten findings, all minor: nine fixed, one kept as a known difference (a tool input that is not an object). Whole suite passes with the race detector, without MongoDB; fuzzing gave no panic and no invalid event.

### 2026-12-23T10:40:35.570Z - For the stories that move readers: they must check that native is user or assistant, not only that it is not a copied request; test result_kind and not whether an extension is there; and treat the summary of an injected step as its first part. Departures from the design are listed in the pull request.

### 2026-12-23T12:19:02.691Z - Main merged in on 2026-12-23. Stays in progress until the design is approved and #124 is merged.

### 2026-12-23T14:46:57.586Z - Design approved and PR #124 merged on 2026-12-23. The notes for later readers are in plan 0042-xa0.
