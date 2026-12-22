---
id: 0261-yt8
title: Typed rows over the session API, with a capability and a version error
purpose: Keep remote file history and command search honest across client and server versions.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:54.873Z"
updated: "2026-12-22T23:06:00.911Z"
started: "2026-12-22T22:04:11.712Z"
completed: "2026-12-22T22:18:38.340Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-6
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 24
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0257-tub", "depends"]
  plans:
    - ["0038-vw4", "included", ["4.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Typed rows over the session API, with a capability and a version error

## Problem Statement

`/file-events` and `/bash-events` return raw documents that the client parses. With no compatibility window, a new client against a server that has not been redeployed must get a clear error, never an empty history.

The full task, with interfaces, test names and exact values, is section 4.1 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

`TestRemoteFileEventsTypedRows`, `TestCapabilitiesAdvertiseAgentEventsAndVersion`, `TestNewClientAgainstOldServerErrors`.

### 2: Implement

`Capabilities.AgentEvents` (1) and `.Version`; routes answer rows; `remotesession.ErrServerTooOld` with the message plan 0038-vw4 section 4.1 fixes; `sessionmcp` returns it as a tool error.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./server/sessionapi/ ./session/remotesession/ ./session/sessionmcp/`

## Work Log

### 2026-12-22T22:18:37.954Z - Task 4.1 implemented fbc30e7, fix round f5c4d54 (capabilities fetched under a mutex, only a definitive answer cached, transport failures retried; sessiontest.RunOnly exact names), reviewed clean; criterion 1 ran on the readers trunk f5c4d54: sessionapi, remotesession, sessionmcp all ok. Deferred minors: a waiter on the capability mutex cannot honour its own ctx; hook paths now error against an older server (doc line in 4.2); duplicated stub server in two tests.

### 2026-12-22T23:06:00.911Z - Changed by the whole-branch review of plan 2 (fix F2/F2b, commits e4cd848 and de17992): session.ErrAgentEventsUnsupported is a sentinel that remotesession.ErrServerTooOld satisfies through errors.Is; get_session_context leaves top commands out with a note, prime's SESSION and peers sections degrade with a note, hook peer-guard warns nothing and saves an empty snapshot; file_history and search_commands still fail with ErrServerTooOld. The server's version is repeated in the error only when it is a short release-like string (64-byte cap); the prime notes go through SafeField.
