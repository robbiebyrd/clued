---
id: 0215-95s
title: Server stores, filters and advertises the agent
purpose: A clued server keeps the agent of each session and clients can tell whether it does.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:39.562Z"
updated: "2026-12-21T14:50:39.562Z"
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
    status: pending
  "2":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./server/... ./session/...`
- [ ] [MANUAL] PROTOCOL.md documents `agent`, the `agents` filter and the capabilities route
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log
