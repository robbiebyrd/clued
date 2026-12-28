---
id: 0358-wvt
title: In a diff recorded as one text, a removed closing tag ends a private span for the lines added after it
purpose: A private part of a file stays masked in a Codex diff when an edit removes or moves its closing tag.
type: bugs
status: pending
priority: "3"
effort: M
created: "2026-12-28T17:18:44.637Z"
updated: "2026-12-28T17:18:44.637Z"
tags:
  - capture
  - privacy
  - codex
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/redact/carry.go
      - mind-palace/session/redact/redact.go
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
---

# In a diff recorded as one text, a removed closing tag ends a private span for the lines added after it

## Problem Statement

Since 0354-he4 the lines of an edit that Claude Code records one by one (`structuredPatch`) are read as two texts, the file as it was and as it is, so that the closing tag of a removed line does not end the span of the line added for it. A diff that is recorded as one string, as Codex does (`unified_diff`), is still read as one text: a removed line that holds `</private>` ends the span, and the added lines after it are stored in clear although they are inside the span in the new file. Read from the code while 0354-he4 was built, on 2026-12-28, and stated in the guide as a limit; not reproduced with a test, and not checked against a recording of Codex.

**Impact:** Text between private tags can be stored in clear from a Codex edit that touches the line of the closing tag.

## Steps

### 1: Reproduce

A failing test with a diff in the form that the recordings of the pinned Codex hold (`session/agents/codex/testdata/README.md`).

### 2: Decide

Whether masking parses a unified diff inside a string (it must then recognise one reliably, and a text that only looks like a diff would be masked differently), or the limit stays as stated.

### 3: Build

In `session/redact`, with the rule of 0354-he4 for removed and added lines.

### 4: Guide and protocol

The last sentences of "Private spans" in `docs/session-capture.md`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/...`
- [ ] VERIFY: A test shows that an added line inside a private span is masked in a diff recorded as one string, also when a removed line before it holds the closing tag

## Files

- `mind-palace/session/redact/carry.go`
- `mind-palace/session/redact/redact.go`

## Work Log
