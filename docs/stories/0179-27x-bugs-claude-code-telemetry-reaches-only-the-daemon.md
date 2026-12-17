---
id: 0179-27x
title: Claude Code's telemetry reaches only the user's own daemon
purpose: With the daemon down, no other local user who binds its TCP port receives Claude Code's OpenTelemetry logs.
type: bugs
status: pending
priority: "3"
created: "2026-12-17T22:20:15.912Z"
updated: "2026-12-17T22:20:15.912Z"
tags:
  - security
  - daemon
  - local-mode
  - otel
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0174-u4s", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
---

# Claude Code's telemetry reaches only the user's own daemon

## Problem Statement

Story 0174-u4s moved every capture client to the daemon's Unix socket, but Claude Code's own OTLP log export (`/v1/logs`, received by session/otlp) cannot use a Unix socket and still posts to the daemon's TCP loopback port. When the daemon is down, another local user who binds that port receives the `api_request`, `api_error` and `tool_result` events Claude Code exports. A header token does not help: it authenticates the sender, not the receiver.

**Issue:** Found by the review of 0174-u4s (fix-0174-review.md, M1).

**Impact:** On a shared machine, another user can collect a developer's Claude Code telemetry while the daemon is down.

## Steps

### 1: Authenticate the receiver

Serve `/v1/logs` on the daemon over HTTPS with a per-user certificate created under the 0700 config folder, and point Claude Code at it with `OTEL_EXPORTER_OTLP_ENDPOINT` (https) and `OTEL_EXPORTER_OTLP_CERTIFICATE`, written by /clued-setup where it already writes the OTEL settings; or choose another way that makes the exporter refuse a squatter, and record why.

### 2: Docs

PROTOCOL.md, README troubleshooting and /clued-setup describe the receiver and its certificate.

## Acceptance Criteria

- [ ] With the daemon down, a process that listens on the daemon's TCP port receives no OTLP export from Claude Code configured by /clued-setup (its TLS handshake fails)
- [ ] With the daemon up, Claude Code's OTLP logs are still stored and summed by get_session_context
- [ ] VERIFY: cd mind-palace && go test -race ./...

## Work Log
