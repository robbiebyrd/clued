---
id: 0175-6ti
title: Legacy event streams end when their token is revoked
purpose: A revoked or narrowed token stops receiving plan, story and template changes on every kind of stream, not only topic streams.
type: bugs
status: pending
priority: "2"
created: "2026-12-17T21:47:47.646Z"
updated: "2026-12-17T21:47:47.646Z"
tags:
  - security
  - events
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

# Legacy event streams end when their token is revoked

## Problem Statement

Plan 0023-cnz (ruling R40) made topic-mode streams recheck their token every 60 s through `auth.Checker`: a revoked token's stream ends and a narrowed token loses the projects it lost. Legacy streams never run that recheck: the legacy WS `subscribe` on `/ws`, legacy SSE (`GET /api/v1/events` without topic parameters, and the other legacy SSE route if any), and legacy MCP `watch` (without topics). A token revoked from the token file keeps its open legacy streams indefinitely.

**Issue:** server/ws (legacy subscribe), server/httpapi legacy SSE, server/mcpserver watch (legacy path); eventstream.Recheck / the resolver's principal refresh from R40.

**Impact:** A revoked credential keeps reading plan and story changes for as long as its connection stays open.

## Steps

### 1: Recheck legacy streams

Run the same periodic principal refresh on legacy streams on the clued server (`server run`): token gone → end the stream (WS close as for topic streams, SSE ends, watch returns); token no longer allowed the stream's project → end it. Reuse the R40 refresh (`auth.Checker`), do not duplicate it. `mind-palace serve` (no tokens) is unaffected.

### 2: Frames unchanged

Legacy frames stay byte-identical; the existing ws, httpapi SSE and mcpserver watch tests pass unmodified. Document the behaviour in PROTOCOL.md §7.5/§7.6.

## Acceptance Criteria

- [ ] Revoking the token of an open legacy WS subscribe, legacy SSE stream and legacy MCP watch ends each within one recheck period (tests use the injectable period)
- [ ] Narrowing a token to exclude the stream's project ends that legacy stream
- [ ] Existing legacy ws, httpapi SSE and mcpserver watch tests pass unmodified
- [ ] VERIFY: cd mind-palace && go test -race ./...

## Work Log
