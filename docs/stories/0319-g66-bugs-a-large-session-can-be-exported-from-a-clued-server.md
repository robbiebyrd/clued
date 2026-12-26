---
id: 0319-g66
title: A large session can be exported from a clued server
purpose: An export asks for the whole session in one request, which has 10 seconds in all.
type: bugs
status: in_progress
priority: "3"
created: "2026-12-26T16:57:00.343Z"
updated: "2026-12-26T16:57:14.322Z"
started: "2026-12-26T16:57:13.235Z"
tags:
  - remote
  - export
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: in_progress
  "2":
    status: pending
  "3":
    status: pending
---

# A large session can be exported from a clued server

## Problem Statement

`remotesession.FullSession` reads a session with all its transcript lines, subagent lines and hook events in one `GET /sessions/{id}/full`. The client gives each request 10 seconds, the reading of the answer included (`remote.DefaultTimeout`), and no caller asks for more. `session export`, `get_full_session` and the OpenTelemetry export read a session that way. The last two need only a part of it, and `get_full_session` reads all of it again for each page. Found by reading the code on 2026-12-26; not measured.

**Impact:** A session of several days, or one with many subagents, can fail to export over a slow connection, and the server builds one answer of hundreds of megabytes. A restore asks for lines in batches and by subagent, so it is less exposed.

## Steps

### 1: Measure

A synthetic session of 70,000 lines through `remotesession` and the session API: time, size of the answer and memory of both sides.

### 2: Read in parts

An export reads the lines in batches with the routes that exist, so that no request grows with the session and released servers serve it. `get_full_session` asks only for the sections and the page that it shows. The trace export reads what it needs.

### 3: Documents

PROTOCOL.md, where it names the requests of an export.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/export ./session/remotesession`: a large session is exported although one request for all of it would take longer than the time limit, and the bundle is the same as before
- [ ] VERIFY: `cd mind-palace && go test -race ./session/sessionmcp ./session/otel`: a page of `get_full_session` and a trace export do not ask for the whole session, with the same results
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log
