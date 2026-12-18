---
id: 0180-sxn
title: Claude Code's telemetry export trusts the daemon's CA
purpose: Claude Code's OpenTelemetry logs reach the local daemon over HTTPS after /clued-setup, instead of failing the TLS handshake on every machine.
type: bugs
status: in_progress
priority: "2"
created: "2026-12-18T04:46:46.450Z"
updated: "2026-12-18T04:46:46.450Z"
started: "2026-12-18T04:46:46.450Z"
tags:
  - daemon
  - local-mode
  - otel
  - security
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0179-27x", "depends"]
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
  - e30ac9f0-81f2-5103-a107-fd7300da24f7
---

# Claude Code's telemetry export trusts the daemon's CA

## Problem Statement

`hooks/otlp-settings --on` (story 0179-27x) wrote the daemon's CA into `NODE_EXTRA_CA_CERTS` in the `env` block of `~/.claude/settings.json`. Claude Code's exporter does not read it from there: the runtime has loaded its CAs before settings apply (tested with Claude Code 2.1.352 on Linux). Every export fails its handshake, nothing reaches the daemon, and setup and check-setup report no problem. `OTEL_EXPORTER_OTLP_CERTIFICATE` is not read either. The exporter does trust a CA in the system's trust store, also next to a proxy's `NODE_EXTRA_CA_CERTS` in the process environment.

**Issue:** Found while verifying the last test-plan item of PR #81 (`/clued-setup` on a real machine).

**Impact:** Local-mode telemetry (cost, tokens, errors per API request) never arrives; the settings-level `NODE_EXTRA_CA_CERTS` can also shadow a proxy CA exported only in the shell.

## Steps

### 1: session otlp-trust

`mind-palace session otlp-trust [--check | --remove] [--dry-run]` installs the receiver's CA in the system's trust store through `server/stack`'s trust plan (no browser databases) and reports whether the receiver verifies with the system roots (`otlptls.VerifySystem`).

### 2: otlp-settings

`--on` stops writing `NODE_EXTRA_CA_CERTS`, removes clued's, and runs `otlp-trust`; `--off` runs `otlp-trust --remove`; `--keep` removes clued's `NODE_EXTRA_CA_CERTS`. `CLUED_OTLP_TRUST=off` skips the trust store.

### 3: check-setup

Reports an untrusted CA at session start with `otlp-trust --check`, unless a `NODE_EXTRA_CA_CERTS` file in the environment holds the CA.

### 4: Docs

clued-setup, clued-uninstall, PROTOCOL.md, README, docs/server.md and CLAUDE.md describe the trust store instead of `NODE_EXTRA_CA_CERTS`.

## Acceptance Criteria

- [ ] VERIFY: `go test ./cli/ ./session/otlptls/ ./server/stack/ ./plugin/` passes
- [ ] [MANUAL] On Linux, a `claude -p` started with only the settings `otlp-settings --on` wrote reaches the daemon over HTTPS once the CA is in the system store, and fails the handshake without it
- [ ] [MANUAL] On macOS, the same check with the CA in the login keychain

## Work Log
