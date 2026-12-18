---
id: 0178-q9k
title: WebSocket operations stop when their token is revoked or narrowed
purpose: A revoked or narrowed token can no longer read or write plans and stories on a /ws connection it opened earlier.
type: bugs
status: complete
priority: "2"
created: "2026-12-17T22:10:55.967Z"
updated: "2026-12-17T22:44:05.102Z"
started: "2026-12-17T22:41:22.648Z"
completed: "2026-12-17T22:44:05.101Z"
tags:
  - security
  - server
  - websocket
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0175-6ti", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
---

# WebSocket operations stop when their token is revoked or narrowed

## Problem Statement

Every operation on a `/ws` connection (plan and story reads and writes, the service operations of the legacy protocol) runs on the principal and palace captured when the socket was upgraded, and nothing bounds how long a socket lives. A token revoked or narrowed after the upgrade keeps read and write access on its open socket indefinitely. Story 0175-6ti ends the socket's event streams on revocation, but a socket that never subscribes is never rechecked.

**Issue:** Found by the review of 0175-6ti (fix-0175-review.md, concern b): server/ws handle() runs operations on the upgrade-time principal.

**Impact:** A revoked credential keeps changing a project's plans and stories for as long as its connection stays open.

## Steps

### 1: Check each operation

Before each /ws operation on the clued server, refresh the connection's principal through the R40 refresh (`auth.Checker` via the event resolver, cached so a busy socket does not read the token file per frame) and check it is still allowed the connection's project; a revoked token closes the socket (1008 or the topic streams' close, documented), a narrowed one answers the operation with `forbidden`. `mind-palace serve` (no tokens) is unaffected.

### 2: Docs

PROTOCOL.md §7.6 describes when a /ws operation is refused or the socket closed after revocation.

## Acceptance Criteria

- [x] After its token is revoked, an open /ws connection that never subscribed can neither read nor write a plan or story
- [x] After its token is narrowed to exclude the connection's project, operations on that socket are refused with forbidden
- [x] Existing ws tests pass unmodified, and serve mode is unaffected
- [x] VERIFY: cd mind-palace && go test -race ./...

## Work Log

### 2026-12-17T22:41:46.139Z - Fixed on fix/0175 with 0175-6ti, merged (15460d5). Each /ws operation rechecks the token (a good result reused for at most 1 s): revoked answers unauthorized then closes with 1013 token revoked; narrowed off the socket's project answers forbidden; a topic subscribe is authorized as the token stands now.
