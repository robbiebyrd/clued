---
id: 0244-35c
title: agent_event projection and the store decorator
purpose: Store a normalized, content-free summary of every hook event next to its raw payload.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:33.976Z"
updated: "2026-12-22T17:25:12.906Z"
started: "2026-12-22T17:07:37.061Z"
completed: "2026-12-22T17:25:12.906Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-4
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 8
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0240-vkv", "depends"]
    - ["0222-7wb", "included"]
  plans:
    - ["0037-krm", "included", ["4.1"]]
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

# agent_event projection and the store decorator

## Problem Statement

Stored hook events are raw Claude Code payloads. Readers need agent-neutral fields to query, and a Codex event captured metadata-only would lose its file paths, which live in `tool_input.command`.

The full task, with interfaces, test names and exact values, is section 4.1 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

`TestProjectionHoldsNoContent`, `TestProjectionTypesAreWalkable`, and the `sessiontest` decorator cases of plan 0037-krm section 4.1 Step 1.

### 2: `Projection` and `agentstore.Wrap`

Built from maps, slices, strings, numbers and booleans only; clued's own records (`session.CluedRecordNames`) get agent `clued`; a missing `clued_agent` means `claude-code`; an undecodable payload gets kind `other`.

### 3: Command privacy

`WithoutContent` and `PurgeContent` (both stores) drop `agent_event.tool.command`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./agenthook/... ./session/...`
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test ./session/mongosession/`
- [x] VERIFY: A metadata-only capture of a shell call stores no `agent_event.tool.command`, and a secret in a command inside `agent_event` is masked (sessiontest cases pass on both stores)

## Work Log

### 2026-12-22T17:07:39.502Z - Implemented on branch agent-hooks-4.1 (27fe72f). In-memory tests pass; Mongo suite NOT verified (hung). Note: agentstore.Wrap must sit outside redact.FromConfig per implementer; review checking whether that leaks secrets into the projection.

### 2026-12-22T17:11:25.275Z - Review approved, no Critical/Important. Merged into agent-hooks. Parked minors: Wrap-outside-redaction ordering needs a wiring test in 4.2; WithoutContent doc reflow; unexport agentstore.Store/DefaultAgent unless 4.2 uses them; v:1 numeric compare; FilesIncomplete to be projected after the 3.1 merge. Mongo PurgeContent change unverified (suite hangs here).

### 2026-12-22T17:25:05.625Z - Mongo suite passes on a private mongo:7 container (127.0.0.1:27018) against the merged agent-hooks tree. Earlier hangs: port 27017 on this machine is a TLS+auth mongod, not a test database, so the suite could not complete there (also on pristine main).
