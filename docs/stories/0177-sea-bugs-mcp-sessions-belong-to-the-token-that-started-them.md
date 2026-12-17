---
id: 0177-sea
title: HTTPS /mcp sessions belong to the token that started them
purpose: Knowing an MCP session id never lets another token act as the token that started the session.
type: bugs
status: complete
priority: "1"
created: "2026-12-17T21:47:48.095Z"
updated: "2026-12-17T22:44:00.363Z"
started: "2026-12-17T22:41:22.371Z"
completed: "2026-12-17T22:44:00.363Z"
tags:
  - security
  - mcp
  - server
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
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
---

# HTTPS /mcp sessions belong to the token that started them

## Problem Statement

The clued server's HTTPS `/mcp` endpoint binds an MCP session to the principal of its `initialize` request and sets no go-sdk TokenInfo, so later requests on that session run as the first principal whatever bearer token they carry. A second token holder (another account) who learns a session id (`Mcp-Session-Id`) acts as the first principal: reads their sessions, plans, stories, memory and, since plan 0023-cnz, their event streams through `watch`.

**Issue:** server/clued.go (the /mcp handler and its session/principal binding); the go-sdk streamable HTTP server options.

**Impact:** Cross-account access with a leaked or guessed session id.

## Steps

### 1: Bind and check

Every request on an existing MCP session must carry a bearer whose principal is the session's principal (same token name/account); otherwise 403 (or 404 as the go-sdk does for unknown sessions — pick and document). Prefer the go-sdk's own mechanism if it has one (TokenInfo / auth middleware — check the go-sdk version in go.mod and its docs); otherwise check in the handler before delegating. A token revoked mid-session fails its next request (the auth middleware already rejects it — test it).

### 2: Docs

PROTOCOL.md (the /mcp endpoint) and docs/server.md describe the binding.

## Acceptance Criteria

- [x] A request on an MCP session with a different account's valid token is refused and runs no tool
- [x] A request with a different token of the same account is refused too, or allowed by a documented rule (decide and test)
- [x] The starting token keeps working on its session, and `watch` calls on it are unaffected
- [x] VERIFY: cd mind-palace && go test -race ./...

## Work Log

### 2026-12-17T22:41:45.995Z - Fixed on fix/0177, merged into feat/open-event-protocol (6eaf1c4). The go-sdk's own per-session user check now gets auth.TokenIdentity (account, token name, TokenID, length-prefixed): any other token, including another token of the same account, is answered 404 session not found exactly as for an unknown session, so a session's existence is not revealed. Revoked tokens fail their next request (401). Starting token and watch unaffected.
