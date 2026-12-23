---
id: 0280-jkz
title: OTLP receiver answers 405 with plain text, not a google.rpc.Status body
purpose: Every error the OTLP receiver returns carries the same body shape.
type: bugs
status: complete
priority: "5"
effort: XS
created: "2026-12-23T04:24:01.383Z"
updated: "2026-12-23T07:27:08.058Z"
started: "2026-12-23T06:53:12.425Z"
completed: "2026-12-23T07:27:08.058Z"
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
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/116
progress:
  "1":
    status: complete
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

- [x] VERIFY: cd mind-palace && go test ./session/otlp/...
- [x] [MANUAL] A GET on `/v1/logs` returns 405 with a JSON `google.rpc.Status` body and an `Allow: POST` header

## Work Log

### 2026-12-23T07:21:47.209Z - Implemented, reviewed and the findings fixed; PR #116 open.

### 2026-12-23T07:27:07.576Z - Merged to main in PR #116.
