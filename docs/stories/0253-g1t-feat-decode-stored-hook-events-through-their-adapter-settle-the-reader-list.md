---
id: 0253-g1t
title: Decode stored hook events through their adapter; settle the reader list
purpose: Give every Go reader one way to read a stored hook event, whatever agent wrote it.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:44.367Z"
updated: "2026-12-22T21:14:23.784Z"
started: "2026-12-22T21:08:25.865Z"
completed: "2026-12-22T21:14:23.784Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-1
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 17
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0252-cr2", "depends"]
  plans:
    - ["0038-vw4", "included", ["1.1"]]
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

# Decode stored hook events through their adapter; settle the reader list

## Problem Statement

Readers parse Claude Code's fields from stored documents themselves. Before they move, the list of readers must be confirmed against the code, and Claude Code's post-edit events need patch hunks so line spans are computed alike for both agents.

The full task, with interfaces, test names and exact values, is section 1.1 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Repeat the grep and classify

Record in plan 0038-vw4 which files move, which are transcript readers (0236-td7), clued's own records, or OTLP attributes; a file outside the expected list becomes a step in the story that owns its package.

### 2: Failing tests

`TestDecodeStoredPicksAdapterByCluedAgent` and the two-hunk `PostToolUse` `Edit` golden.

### 3: `agentstore.Decode` and Claude Code hunks

`ErrCluedRecord` for clued's own records; `Hunks` from `tool_response.structuredPatch`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./agenthook/... ./hookguard/`
- [x] [MANUAL] The reader classification is recorded in plan 0038-vw4 section 1.1

## Work Log

### 2026-12-22T21:11:12.852Z - Step 1 grep classification (task 1.1). MOVES HERE (task owning package): session/mongosession, session/memsession, session/query/{files,peers,query}.go, session/otel/otel.go, session/sessionevents/hook.go, session/livestate, session/modeltrack, session/warmroot.go, session/daemon/{daemon,warm}.go, enrichers bash_binaries, bash_outcome, tool_classifier, prompt_features, edit_diff_stats, file_tracker (hook-event enrichers; privacy_redact is NOT one, see own records). TRANSCRIPT READERS (0236-td7): enrichers activity_kind, error_flag, tool_result_detail; query/activities.go, query/verify.go. CLUED OWN RECORDS (stay): session/memory/{memory,edit}.go, session/summary, session/digest, session/limits, session/ingest (LimitsSampled check), server/sessionapi:427, collect/snapshot/snapshot.go, enrichers/privacy_redact.go (memory text), sessionevents/sessionevents.go:281 (routes Memory/Limits/snapshot by name). OTLP (stay): session/otlp/otlp.go, query/telemetry.go. NOT A READER: eval/codesearch/harness.go. OUTSIDE THE EXPECTED LIST: (a) cli/hook_relay.go (hook_event_name, tool_name, ToolInput() in captureRemote and codeSyncRequest: moves with the cli owner, story 0247-omx relay task); (b) session/doc.go (ToolInput/ToolResponse accessors: stay until the last reader is gone) and session/store.go (HookContentFields, metadata-only purge, CluedRecordNames: storage side, stay); (c) the expected cli/hook_listeners.go did not match the grep at all.

### 2026-12-22T21:13:21.816Z - Implemented ecd3b2a (agent-hooks-p2-1.1), reviewed clean. Classification written into plan 0038-vw4 section 1.1 notes; cli/hook_relay.go added as a 3.4 step.
