---
id: 0215-95s
title: Server stores, filters and advertises the agent
purpose: A clued server keeps the agent of each session and clients can tell whether it does.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:39.562Z"
updated: "2026-12-21T15:55:51.999Z"
started: "2026-12-21T15:44:46.780Z"
completed: "2026-12-21T15:55:51.999Z"
tags:
  - server
  - agents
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
  plans:
    - ["0032-z7t", "included", ["3.2"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Server stores, filters and advertises the agent

## Problem Statement

An old server silently drops unknown fields, so Codex sessions would read back as Claude Code. The session API needs the field, the filter and a capabilities route clients check.

## Steps

### 1: Failing tests

Remote conformance, `Capabilities`, `ErrNoAgentSupport` on 404.

### 2: Implement and document

`GET /api/v1/session/capabilities`; PROTOCOL.md.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./server/... ./session/...`
- [x] [MANUAL] PROTOCOL.md documents `agent`, the `agents` filter and the capabilities route
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-21T15:52:43.062Z - GET /api/v1/session/capabilities, remotesession.Capabilities and ErrNoAgentSupport (404), conformance (re-upsert keeps agent; empty agent matches nothing) over mem, mongo and remote; PROTOCOL.md updated.
