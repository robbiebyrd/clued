---
id: 0303-3lg
title: Mask a credential in a session's title at capture
purpose: redactAtCapture masks every line of a session, but the title read from those lines was stored as it was.
type: bugs
status: complete
priority: "2"
created: "2026-12-23T18:28:53.889Z"
updated: "2026-12-23T19:06:10.401Z"
started: "2026-12-23T19:06:02.961Z"
completed: "2026-12-23T19:06:10.401Z"
tags:
  - privacy
  - capture
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 141: https://github.com/robbiebyrd/clued/pull/141
progress:
  "1":
    status: complete
---

# Mask a credential in a session's title at capture

## Problem Statement

With `redactAtCapture` on, the capture wrapper (`session/redact/store.go`) masks lines, hook events, blobs and telemetry. `SetSessionMeta` passed its fields through, so a credential in a generated or custom title was stored unmasked. The same holds for the other facts read from the lines, such as the worktree.

## Steps

### 1: Mask the fields of SetSessionMeta

Pass the fields through the same redactor as the lines, and add a title with a made-up credential to the capture test.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/redact`: no stored document holds a seeded secret, the session's title included
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T19:06:07.982Z - Merged in PR 141. The capture test failed with a made-up credential in a title before the change; the full race suite with MongoDB passes on top of main.
