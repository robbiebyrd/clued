---
id: 0179-27x
title: Claude Code's telemetry reaches only the user's own daemon
purpose: With the daemon down, no other local user who binds its TCP port receives Claude Code's OpenTelemetry logs.
type: bugs
status: complete
priority: "3"
created: "2026-12-17T22:20:15.912Z"
updated: "2026-12-18T01:01:22.530Z"
started: "2026-12-18T01:01:19.164Z"
completed: "2026-12-18T01:01:22.530Z"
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

- [x] With the daemon down, a process that listens on the daemon's TCP port receives no OTLP export from Claude Code configured by /clued-setup (its TLS handshake fails)
- [x] With the daemon up, Claude Code's OTLP logs are still stored and summed by get_session_context
- [x] VERIFY: cd mind-palace && go test -race ./...

## Work Log

### 2026-12-18T01:01:20.315Z - Merged into feat/open-event-protocol (f3897a4) after six review rounds: the daemon takes /v1/logs only over TLS 1.3 on 127.0.0.1:8087 with a name-constrained CA of the user's; hooks/otlp-settings --on/--off/--keep never leave an otlp exporter without an endpoint (--keep always moves a stale endpoint to HTTPS; --off settles the signals whose clued endpoint it removed). Full gate with MongoDB green (101 packages; one pre-existing time-of-day test on main skipped near UTC midnight, 601ca28). Criteria 1 and 2 are verified by the daemon and plugin tests; not yet in a live Claude Code session. Parked: --keep writes NODE_EXTRA_CA_CERTS into settings, which overrides a shell-only proxy CA.
