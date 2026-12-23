---
id: 0222-7wb
title: Ingest Codex hook events
purpose: Codex hook events create Codex sessions and are stored translated.
type: feat
status: in_progress
priority: "3"
created: "2026-12-21T14:50:51.069Z"
updated: "2026-12-23T06:21:02.882Z"
started: "2026-12-23T03:25:00.127Z"
completed: "2026-12-23T03:12:54.827Z"
tags:
  - codex
  - capture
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
    - docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md
    - docs/plans/0032-z7t-impl-implement-clued-for-codex-and-other-agents.md
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/104
  stories:
    - ["0266-xho", "depends"]
  plans:
    - ["0033-tlp", "included", ["5.2"]]
    - ["0037-krm", "included"]
    - ["0038-vw4", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Ingest Codex hook events

## Problem Statement

`session/ingest` treats every event as Claude Code's.

## Steps

### 1: Failing tests

Per plan 0032-z7t section 5.2, including a golden that Claude Code events are unchanged.

### 2: Implement

`clued_agent`, `codex.Event`, `ProjectPath` from cwd.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/ingest`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`
- [ ] [MANUAL] The Codex sessions already stored without an agent (on Clued Cloud: 01a29fbc…, 01a29fbe…, 01a29fbf…) are relabelled codex from their agent_event rows, or the story records why not
- [x] A Codex hook event through ingest creates a session with agent codex and a project_path in the decoded form backfill stores for Claude Code (the cwd encoded then decoded, as restore expects); a Claude Code session document gains no agent key; session find --agent codex lists it and --agent claude-code does not (test on the memory, Mongo and remote stores)

## Work Log

### 2026-12-22T17:51:52.776Z - Blocked (2026-12-22): design 0036-how replaces this story's approach (Codex events become an adapter of the agent-neutral hook library, not a translation into Claude Code's shape). The capture half is carried by plan 0037-krm and the rest by plan 0038-vw4; do not start it from plan 0033.

### 2026-12-22T19:21:14.018Z - Carried out by plan 1 of design 0036-how (0037-krm)

### 2026-12-22T22:28:27.987Z - Hook-event half carried out by plan 2 of design 0036-how (0038-vw4): Codex hook events are projected to agent_event at insert and back-filled by the filler; the enrichers and readers work on the projection.

### 2026-12-23T03:12:46.391Z - Done by plans 0037-krm (#97) and 0038-vw4 (#98, #99), all on main as v1.2.49: Codex hook events are ingested by hook run --agent codex (the capture listener; the relay in remote mode), projected to agent_event at insert and back-filled, and read by the enrichers and readers; go test ./session/ingest and the full suite pass. The remote-mode drop of Codex events through catch-up is bug 0266-xho.

### 2026-12-23T03:25:08.549Z - Reopened (2026-12-23, accepted by Robbie): criterion 'Codex hook events create Codex sessions' is not met. ingest.upsertSession (session/ingest/ingest.go:232) sets neither Agent nor ProjectPath, so hook-captured Codex sessions are stored as Claude Code: on Clued Cloud session find --agent codex is empty and the Codex sessions 01a29fbc/01a29fbe/01a29fbf list as claude-code. The fix is carried by bug 0266-xho; two criteria added.

### 2026-12-23T05:37:11.604Z - Criterion wording changed (2026-12-23, controller ruling after review of 0266-xho): project_path is the decoded form backfill already stores for Claude Code, not the encoded folder name; the encoded form would break restore, which encodes the stored value again.

### 2026-12-23T06:04:08.152Z - Rebuilt on main after the documentation restructure (2026-12-23): branch feat/codex-mcp-repo carries the reviewed code commits of feat/codex-continue, docs moved into the new layout; tests pass (race, MongoDB suites, plugin).

### 2026-12-23T06:04:53.393Z - PR #104 opened (2026-12-23): https://github.com/robbiebyrd/clued/pull/104

### 2026-12-23T06:19:02.573Z - PR #104 merged (2026-12-23).

### 2026-12-23T06:21:02.882Z - Criterion 4 checked (2026-12-23): session/ingest TestACodexEventStoresTheSessionWithItsAgentAndProjectPath and TestAClaudeCodeEventStoresNoAgentKey, session/query's agent filter test, cli TestMigrateSessionAgents* (find --agent codex), remotesession tests; all pass on main after #104.
