---
id: 0319-g66
title: A large session can be exported from a clued server
purpose: An export asks for the whole session in one request, which has 10 seconds in all.
type: bugs
status: complete
priority: "3"
created: "2026-12-26T16:57:00.343Z"
updated: "2026-12-26T20:09:27.181Z"
started: "2026-12-26T16:57:13.235Z"
completed: "2026-12-26T18:59:36.581Z"
tags:
  - remote
  - export
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 189: https://github.com/robbiebyrd/clued/pull/189
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./session/export ./session/remotesession`: a large session is exported although one request for all of it would take longer than the time limit, and the bundle is the same as before
- [x] VERIFY: `cd mind-palace && go test -race ./session/sessionmcp ./session/otel`: a page of `get_full_session` and a trace export do not ask for the whole session, with the same results
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T17:59:25.741Z - 2026-12-26: written and in review. A synthetic session of 70,000 lines, 20 subagents and 40,000 hook events failed at 10 s; now it is exported in 35 s with 244 requests, the largest of 10 MB in place of 453 MB, and the first page of get_full_session takes 0.24 s. The hook events have no route on released servers: there one request for the whole session stays, with 5 minutes. A new route gives them in pages.

### 2026-12-26T18:55:52.982Z - 2026-12-26: a review found that two long lines beside each other still ran out of time, and six smaller points; all corrected. The whole race suite with MongoDB passed (123 packages).

### 2026-12-26T18:59:35.693Z - 2026-12-26: merged (PR 189).

### 2026-12-26T20:09:27.181Z - 2026-12-26: checked with release 1.2.82 against a clued server that has the new routes: a session of 840 MB was exported whole in 198 s, its lines in order and without a gap. It took 8 GB of memory on the client, which 0320-ww1 is about.
