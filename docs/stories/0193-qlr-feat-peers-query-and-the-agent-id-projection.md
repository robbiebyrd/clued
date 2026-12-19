---
id: 0193-qlr
title: Peers query and the agent_id projection
purpose: Find the other live agents of a repository, sessions and subagents, with the files they edited, in two store calls.
type: feat
status: pending
priority: "3"
created: "2026-12-19T01:07:34.041Z"
updated: "2026-12-19T01:08:28.926Z"
tags:
  - context
  - peers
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
  plans:
    - ["0029-8t0", "included", ["1.1"]]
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
---

# Peers query and the agent_id projection

## Problem Statement

No query says which agents are working in a repository right now. Live state alone is not enough: a crashed session stays `working`. And the parallel agents of one session are subagents, not sessions, so they can be told apart only by the `agent_id` on their hook events. `FileEvents` does not project that field today.

**Impact:** The `peers` report cannot be built, and it would miss the subagent case that motivated it.

## Steps

### 1: Confirm agent_id on captured hook events

Read a stored PreToolUse event of a subagent's tool call and record in the work log whether `agent_id` and `agent_type` are present. Absent means grouping by agent is a no-op: say so in the story and in plan 0028-yf9's edge cases.

### 2: Project agent_id and agent_type in FileEvents

Add a failing `sessiontest` case. Then project both fields in `store.go` (doc), `memsession` and `mongosession`, and in PROTOCOL.md's `POST /file-events` row.

### 3: Peers query

Write the failing tests described in plan 0029-8t0 section 1.1, step 4. Then implement `Service.Peers` with two store calls (FindSessions for the origin with live states working and waiting and last seen within 30 minutes; FileEvents for those ids plus Self). Group by session and agent. Drop Self's main thread and keep Self's subagents. Make paths relative to the project path. Return Self's edited paths too.

### 4: Run the suites

`go test -race ./session/...` and the same with `MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27031` for `./session/mongosession/ ./session/query/`.

## Acceptance Criteria

- [ ] [MANUAL] The work log records whether captured subagent hook events carry `agent_id` and `agent_type`
- [ ] VERIFY: `FileEvents` returns `agent_id` and `agent_type` on memsession and mongosession; `sessiontest` checks it and PROTOCOL.md lists it
- [ ] VERIFY: `Peers` returns live sessions of the origin (working or waiting, seen in the last 30 minutes) and subagents with edits in the window, including the current session's subagents but not its main thread
- [ ] VERIFY: Ended, stale-working, other-origin and other-account sessions are not peers; reads do not count as files
- [ ] VERIFY: `go test -race ./session/...` passes with and without `MIND_PALACE_TEST_MONGODB_URI`

## Files

- `mind-palace/session/query/peers.go` - new: Peers query
- `mind-palace/session/query/peers_test.go` - new
- `mind-palace/session/store.go` - FileEvents doc
- `mind-palace/session/memsession/memsession.go` - projection
- `mind-palace/session/mongosession/mongosession.go` - projection
- `mind-palace/session/sessiontest/sessiontest.go` - conformance case
- `PROTOCOL.md` - POST /file-events row

## Work Log

### 2026-12-19T01:08:28.926Z - Claude Code's hooks reference (https://code.claude.com/docs/en/hooks) says a subagent's PreToolUse and PostToolUse input carries agent_id (the subagent's id) and agent_type. It does not say that session_id is the parent session's in that case. Step 1 must confirm both against captured events: agent_id present on a subagent's file events, and those events stored under the parent session id.
