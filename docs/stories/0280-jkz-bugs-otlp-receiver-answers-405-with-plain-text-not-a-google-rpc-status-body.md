---
id: 0280-jkz
title: OTLP receiver answers 405 with plain text, not a google.rpc.Status body
purpose: Every error the OTLP receiver returns carries the same body shape.
type: bugs
status: in_progress
priority: "5"
effort: XS
created: "2026-12-23T04:24:01.383Z"
updated: "2026-12-23T06:53:12.425Z"
started: "2026-12-23T06:53:12.425Z"
tags:
  - otlp
  - server
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
progress:
  "1":
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# OTLP receiver answers 405 with plain text, not a google.rpc.Status body

## Problem Statement

`mind-palace/session/otlp/handler.go:106` answers a method other than POST with `http.Error`, a plain-text body, while every other error of the receiver (415, 400, 413, 503) carries a `google.rpc.Status` JSON body as OTLP/HTTP specifies. Found by the verification of `PROTOCOL.md` section 7.10 (story 0271-i33). Minor: an exporter never sends anything but POST.

**Impact:** A client that parses error bodies as Status gets a parse error on 405 instead of a message.

## Steps

### 1: Use the Status writer

Answer 405 through the same helper the other errors use, with `Allow: POST`.

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && go test ./session/otlp/...
- [ ] [MANUAL] A GET on `/v1/logs` returns 405 with a JSON `google.rpc.Status` body and an `Allow: POST` header

## Work Log
