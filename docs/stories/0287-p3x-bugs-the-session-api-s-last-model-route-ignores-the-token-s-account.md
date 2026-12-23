---
id: 0287-p3x
title: The session API's last-model route ignores the token's account
purpose: An account can read only its own sessions' data through every session API route.
type: bugs
status: complete
priority: "2"
created: "2026-12-23T07:21:51.795Z"
updated: "2026-12-23T19:07:02.644Z"
started: "2026-12-23T07:22:09.291Z"
completed: "2026-12-23T19:07:02.644Z"
tags:
  - server
  - session
  - security
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 140: https://github.com/robbiebyrd/clued/pull/140
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# The session API's last-model route ignores the token's account

## Problem Statement

`POST /api/v1/session/transcript-lines/last-model` (`Lookup.LastModelBefore`) looks a session up by its id alone. A caller with a valid token who knows another account's session id gets the name of the model used in it. PROTOCOL.md 7.3 says the account is applied to every read, which is not true for this route.

**Issue:** Found while fixing the same hole in the by-tool-use route (0267-2fb).

**Impact:** Small leak across accounts (a model name, and whether a session id exists) on a server shared by several accounts. Clued Cloud implements the same port.

## Steps

### 1: Put the account on the port

`LastModelBefore` takes the account, as `HookEventIDsByToolUse` does since 0267-2fb: filtered in memsession and mongosession (an empty account matches lines stored without one or with an empty one), the server passes the token's account, the model enricher passes the account of the line or event it enriches. Clued Cloud must follow the signature.

### 2: Sweep the other routes

Check every session API route and every `Lookup` method for the same omission and fix or list what is found.

## Acceptance Criteria

- [x] VERIFY: With account A's token the route returns no model for a session stored under account B, in the memory, MongoDB and remote stores (sessiontest)
- [x] VERIFY: The model enricher still fills the model of lines and hook events of the same account, and of ones stored without an account
- [x] [MANUAL] The work log lists every session API route with how it is limited to the account

## Work Log

### 2026-12-23T19:06:57.426Z - Every route of /api/v1/session takes the account from the token, never from the body. Account set on the query, the store filters by it: sessions/find, transcript-lines/query, bash-events, memory-events, memory-delete, file-events, error-lines, transcript-search, usage-totals, sessions/delete, limit-samples, otel-events/query, activities, state-changes, rejected-tool-uses. Account passed to the store call: sessions/{id}, full, touch, git, model, state, meta, hook-events/by-tool-use, transcript-lines/last-model, transcript-lines/count, subagents, subagent-lines/query, blobs/query. Account stamped on what is stored, and left out when another account holds the session: PUT sessions, transcript-lines, subagent-lines, blobs. Insert only, account stamped: hook-events, otel-events. No session data: capabilities.

### 2026-12-23T19:06:58.084Z - Merged in PR 140 with the wider change that keeps session writes and reads to the token's account. The shared ownership cases run on memory, MongoDB and HTTP.
