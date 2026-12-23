---
id: 0267-2fb
title: The session API's hook-events-by-tool-use route ignores the token's account
type: bugs
status: complete
priority: "3"
created: "2026-12-22T22:44:39.245Z"
updated: "2026-12-23T07:26:50.412Z"
started: "2026-12-23T06:53:02.214Z"
completed: "2026-12-23T07:26:50.412Z"
tags: []
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/115
  plans:
    - ["0038-vw4", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# The session API's hook-events-by-tool-use route ignores the token's account

## Problem Statement

`POST /api/v1/session/hook-events/by-tool-use` passes the request's session id and tool-use ids straight to `Store.HookEventIDsByToolUse`, which has no account parameter, so the lookup is not scoped to the token's account like every other session route. The route returns only event ids, but it lets one account learn whether another account holds an event for a given tool-use or call id (a cross-account id oracle). It predates plan 0038-vw4, whose readers now match `agent_event.tool.call_id` through it; the whole-branch review of that plan declined to judge it and asked for a story.

**Issue:** `server/sessionapi/sessionapi.go` `hookEventIDsByToolUse`: `a.store.HookEventIDsByToolUse(r.Context(), body.SessionID, body.ToolUseIDs)` with no account; the port `session/store.go` `HookEventIDsByToolUse(ctx, sessionID, toolUseIDs)` has none either.

**Impact:** Low: ids only, and the only caller in this repository is the `hook-linker` enricher through the daemon's own store. On a shared clued server it is still an id oracle across accounts.

## Steps

### 1: Account on the port

Add the account to `HookEventIDsByToolUse(ctx, accountID, sessionID, toolUseIDs)` on `session.Store`; filter on `account_id` in memsession and mongosession; extend the sessiontest case so a second account's event is not returned.

### 2: Server and client

sessionapi passes the token's account; remotesession passes the client's account; `hook-linker` passes the config's account.

### 3: Docs

PROTOCOL.md's route table says the route is scoped to the token's account.

## Acceptance Criteria

- [x] VERIFY: A request with account A's token returns no id for an event stored under account B, in all three stores (sessiontest over memsession, mongosession and remotesession/httptest).
- [x] VERIFY: The `hook-linker` enricher still links Claude Code and Codex hook events to transcript lines of the same account.
- [x] [MANUAL] PROTOCOL.md's route table says the route is scoped to the token's account.

## Work Log

### 2026-12-23T07:21:43.767Z - Implemented, reviewed and the findings fixed; PR #115 open.

### 2026-12-23T07:26:49.738Z - Merged to main in PR #115.
