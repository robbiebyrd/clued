---
id: 0239-cio
title: Adapter conformance suite and the Claude Code adapter (from agenthooks)
purpose: Decode and encode Claude Code hooks through an adapter that any later agent's adapter is tested like.
type: feat
status: complete
priority: "2"
effort: L
created: "2026-12-22T16:27:28.563Z"
updated: "2026-12-22T17:02:59.073Z"
started: "2026-12-22T17:00:32.989Z"
completed: "2026-12-22T17:02:59.073Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-2
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 3
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0238-qbl", "depends"]
  plans:
    - ["0037-krm", "included", ["2.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Adapter conformance suite and the Claude Code adapter (from agenthooks)

## Problem Statement

Claude Code's payload shape is parsed in several places. Design 0036-how copies the Claude Code codec from speakeasy-api/agenthooks v0.7.7 (MIT) rather than importing the module, which requires its notice to travel with the copy.

The full task, with interfaces, test names and exact values, is section 2.2 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Verify Claude Code's `additionalContext` cap

Ask the claude-code-guide agent; set `claudecode.ContextLimit` (10000 unless the answer differs); record the source in the plan and tick the design's open question.

### 2: Fixtures and failing conformance test

Upstream's 12 Claude payloads plus recorded `Write`, `Edit`, `MultiEdit`, `NotebookEdit`, `Read`, `Glob`, `LS`, `CwdChanged`, `FileChanged`, `StopFailure`; the reply cases of plan section 2.2 Step 2 (context alone carries no `permissionDecision`).

### 3: `agenthooktest.Check` and the adapter

Adapt `codec.go`, `codec_claudecode.go`, the tool-kind, MCP-name and `SynthesizeToolID` logic, the capability row and the matcher compiler, each file with the attribution header.

### 4: Goldens

Refresh with `-update`, read each by eye, run again without it.

### 5: Licence

`LICENSE.agenthooks`, `UPSTREAM.md`, both NOTICE files, and `TestCopiedCodeAttribution` in `plugin/license_test.go`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./agenthook/claudecode/ ./agenthook/agenthooktest/`
- [x] VERIFY: `cd mind-palace && go test ./plugin/ -run 'License|Notice|Copied'`
- [x] [MANUAL] Claude Code's context cap is recorded in plan 0037-krm with its source

## Work Log

### 2026-12-22T17:00:35.326Z - Implemented (e872577, 9f18f6a); review approved after one fix round (PermissionRequest reply shape, stricter licence test). Open: criterion 3 — Claude Code's additionalContext cap (ContextLimit 10000) is unverified; deferred to the final pass, so the story stays in_progress.

### 2026-12-22T17:02:58.399Z - Context cap verified via claude-code-guide: 10 000 characters (code.claude.com/docs/en/hooks.md, JSON output); recorded in plan 0037-krm section 2.2 Step 1. ContextLimit stays 10000; confirm against the page itself in the final pass.
