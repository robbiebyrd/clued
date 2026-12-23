---
id: 0289-k61
title: A 401 on the clued server's /v1/logs is not a google.rpc.Status
purpose: An OTLP exporter gets the error body the protocol promises on every failure.
type: bugs
status: complete
priority: "4"
created: "2026-12-23T07:21:55.027Z"
updated: "2026-12-23T07:45:45.620Z"
started: "2026-12-23T07:22:16.863Z"
completed: "2026-12-23T07:45:45.620Z"
tags:
  - server
  - otel
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/119
progress:
  "1":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# A 401 on the clued server's /v1/logs is not a google.rpc.Status

## Problem Statement

PROTOCOL.md 7.10 says every OTLP error carries a `google.rpc.Status`, but on the clued server the auth middleware answers a missing or wrong token first, with clued's own JSON envelope (`server/auth/auth.go`).

**Issue:** Found while fixing the 405 body (0280-jkz).

**Impact:** Low: exporters mostly act on the status code; the body and the document disagree.

## Steps

### 1: Make them agree

Confirm it with a request to the server's handler, then answer 401 on the OTLP paths with a `google.rpc.Status` in the request's encoding (keeping `WWW-Authenticate` if it is sent), or correct PROTOCOL.md if the middleware must stay uniform.

## Acceptance Criteria

- [x] VERIFY: A test sends an unauthenticated POST to `/v1/logs` on the clued server and checks the body PROTOCOL.md 7.10 describes

## Work Log

### 2026-12-23T07:45:43.948Z - Merged to main in PR #119.
