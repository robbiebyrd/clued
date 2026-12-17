---
id: 0174-u4s
title: Local clients reach the daemon over a Unix socket in the owner-only config folder
purpose: No other local user can stand in for the daemon and receive prompts, tool inputs or event batches.
type: bugs
status: complete
priority: "1"
created: "2026-12-17T21:47:47.382Z"
updated: "2026-12-17T23:41:16.137Z"
started: "2026-12-17T22:41:22.727Z"
completed: "2026-12-17T23:41:16.137Z"
tags:
  - security
  - daemon
  - local-mode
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
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
---

# Local clients reach the daemon over a Unix socket in the owner-only config folder

## Problem Statement

In local mode the hooks (`hooks/event-relay`, `hooks/session-start`) `curl` full hook payloads (prompts, tool inputs) to `http://127.0.0.1:<port>/event`, and local commands post event batches to `/publish` (events.HTTPPublisher). When the daemon is down, any other local user can bind that port and receive all of it. The user chose to fix this with a Unix socket: the daemon also listens on a socket inside the owner-only config folder (`~/.claude/plugins/data/clued`, mode 0700), and clients that write (hooks to `/event`, the forwarder to `/publish`, any other local client that posts capture data) use it. TCP stays for the event socket that editors and browsers use (`/ws`, `/api/v1/events`, the ticket mint). Windows keeps TCP.

**Impact:** On a shared machine, another user can collect a developer's prompts and tool inputs.

## Steps

### 1: The daemon listens on a socket

`daemon.Run` also listens on `<config dir>/daemon.sock` (config key and `CLUED_*` env override in the existing style; created with mode 0600 inside the 0700 folder; a stale socket file left by a dead daemon is removed only after confirming nothing answers; refuses a path that is a symlink or not owned by the user). It serves the capture routes there (`/event`, `/publish`, `/health` and whatever the hooks and cli call); on TCP, `/event` and `/publish` are refused once the socket is in use (decide and document whether TCP keeps them for Windows only).

### 2: Hooks use it

`hooks/event-relay` and `hooks/session-start` (and any other hook that posts to the daemon) use `curl --unix-socket <path> http://daemon/event` when the socket exists, keeping the WAL fallback when it does not; never fall back to TCP for capture data on Linux or macOS. `go test ./plugin/` covers it (the tests run the real bash scripts).

### 3: Local commands use it

The HTTPPublisher forwarder (cli/session.go) and every cli path that posts to the daemon dial the socket; a missing socket means the daemon is down (fail closed, counted, never blocking).

### 4: Docs

PROTOCOL.md §4 (the daemon), README troubleshooting, CLAUDE.md, docs; /clued-setup and /clued-uninstall handle the socket file.

## Acceptance Criteria

- [x] With the daemon down, a process of the same machine that listens on the daemon's TCP port receives no hook payload and no /publish batch from the hooks or the cli
- [x] The socket file is 0600 inside the 0700 config folder, a symlinked or foreign-owned path is refused, and a stale socket of a dead daemon is replaced
- [x] Hooks, `hook relay` fallbacks and the WAL keep working; `go test ./plugin/` passes with jq installed
- [x] VERIFY: cd mind-palace && go test -race ./...

## Work Log

### 2026-12-17T23:41:15.822Z - Merged into feat/open-event-protocol (6839232) after four review rounds. A test of this story, TestHandlerKeepsCaptureOnTCPWithoutASocket, used the previous subtest's closed store and panicked with MongoDB; d20b121 runs it per store and makes newFixture refuse a missing store. Full gate with MongoDB green on d20b121 (100 packages, plugin tests with jq).
