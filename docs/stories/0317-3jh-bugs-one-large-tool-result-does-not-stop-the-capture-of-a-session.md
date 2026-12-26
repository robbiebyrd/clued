---
id: 0317-3jh
title: One large tool result does not stop the capture of a session
purpose: With a clued server, a saved tool result of 64 MiB keeps every later file of the session from being stored.
type: bugs
status: in_progress
priority: "2"
created: "2026-12-26T16:02:49.540Z"
updated: "2026-12-26T16:03:02.075Z"
started: "2026-12-26T16:02:59.396Z"
tags:
  - remote
  - capture
  - redaction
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
  "4":
    status: pending
  "5":
    status: pending
---

# One large tool result does not stop the capture of a session

## Problem Statement

With `redactAtCapture`, `session/catchup` masks a saved tool result before it asks the store whether it takes one of that size. On a file of 64 MiB the patterns run for about 36 seconds and look at no deadline. The hook is cut off after 10 seconds, and the state is only saved at the end of a run, so the next hook starts again with the same transcript lines and the same file. `hook.log` then has a line "background listener capture: timeout" for each such hook. Measured on 2026-12-26 with a session of six days: the state had not moved for hours.

**Impact:** New transcript lines still arrive, but are sent again with each hook. Saved results that come after the large one, and changed subagent files, may never be stored. Each hook uses a processor for 10 seconds.

## Steps

### 1: Tests first

A session with one very large saved result, new transcript lines and other files: today the state does not move and the other files are missing. For the masking, a comparison of old and new results over many generated texts.

### 2: Size before content

A file that is larger than any store takes is not read and not masked. It counts as refused, as now, until it changes. The daemon goes the same way.

### 3: Progress is kept

The state is saved when the transcript is through, and as files are stored, so a run that is cut off is not repeated. Nothing is marked as stored that is not.

### 4: Faster patterns

A built-in rule runs its pattern only near a text that every match holds; `github-token` now looks for an underscore, which nearly every text has. The result must be the same, byte for byte.

### 5: Documents

PROTOCOL.md, where it says how the catch-up goes on and what is refused.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/catchup ./session/tail`: with a file above the limit the run ends in time, the other files are stored, and a run that is cut off keeps what it stored
- [ ] VERIFY: `cd mind-palace && go test -race ./session/redact`: every built-in rule gives the same result as its plain pattern on generated texts, matches at the borders included
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T16:03:02.075Z - 2026-12-26: found while the hook log was checked; the time was measured on a private copy. Started on a branch of its own.
