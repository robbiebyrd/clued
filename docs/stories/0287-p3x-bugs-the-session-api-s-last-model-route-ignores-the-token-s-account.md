---
id: 0287-p3x
title: The session API's last-model route ignores the token's account
purpose: An account can read only its own sessions' data through every session API route.
type: bugs
status: in_progress
priority: "2"
created: "2026-12-23T07:21:51.795Z"
updated: "2026-12-23T07:22:09.291Z"
started: "2026-12-23T07:22:09.291Z"
tags:
  - server
  - session
  - security
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: pending
  "2":
    status: pending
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

- [ ] VERIFY: With account A's token the route returns no model for a session stored under account B, in the memory, MongoDB and remote stores (sessiontest)
- [ ] VERIFY: The model enricher still fills the model of lines and hook events of the same account, and of ones stored without an account
- [ ] [MANUAL] The work log lists every session API route with how it is limited to the account

## Work Log
