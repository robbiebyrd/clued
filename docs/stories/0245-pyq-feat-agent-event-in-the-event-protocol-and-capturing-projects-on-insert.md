---
id: 0245-pyq
title: agent_event in the event protocol, and capturing() projects on insert
purpose: Carry the projection on the event hub's hook events and add it to every stored event.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:35.271Z"
updated: "2026-12-22T17:28:11.371Z"
started: "2026-12-22T17:25:14.080Z"
completed: "2026-12-22T17:28:11.371Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-5
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 9
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0244-35c", "depends"]
    - ["0222-7wb", "included"]
  plans:
    - ["0037-krm", "included", ["4.2"]]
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
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# agent_event in the event protocol, and capturing() projects on insert

## Problem Statement

The hub's hook events will carry `agent_event` once the store fills it, so the catalogue's 30 hook schemas, goldens, AsyncAPI and PROTOCOL.md must describe it. None of the schemas uses `$ref`, so the definition is generated into each.

The full task, with interfaces, test names and exact values, is section 4.2 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

`TestHookSchemasCarryAgentEvent`, `TestProjectionValidatesAgainstSchema`, `TestCapturingProjects`.

### 2: Schema and generator

`agent-event.json` (with the OTel GenAI name table) and `events/internal/genagentevent`, run by `go generate ./events/`.

### 3: Goldens, AsyncAPI, PROTOCOL.md

Diffs only add `agent_event`.

### 4: Wire `capturing()`

`agentstore.Wrap(redact(sessionevents(store)), adapters.Default())`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./events/... ./cli/`
- [x] VERIFY: `cd mind-palace && go generate ./events/ && git diff --exit-code events/schemas`

## Work Log

### 2026-12-22T17:28:06.115Z - Implemented (dc8c240, fb08180); review approved, no Critical/Important. Parked (comment polish for the end): misleading 'stored unredacted' wording in agentstore/store.go and cli/session.go (a swapped chain loses data, it does not leak); only one assertion pins Wrap-outside-redaction (the ghp_ test does not); brittle %T check; storedHookEvents doc.
