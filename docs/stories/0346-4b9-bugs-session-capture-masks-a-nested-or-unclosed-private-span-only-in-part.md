---
id: 0346-4b9
title: Session capture masks a nested or unclosed private span only in part
purpose: What a user marks private is not stored.
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-28T14:47:20.783Z"
updated: "2026-12-28T17:45:48.174Z"
started: "2026-12-28T16:15:30.827Z"
completed: "2026-12-28T16:59:33.054Z"
tags:
  - capture
  - security
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/redact/
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Session capture masks a nested or unclosed private span only in part

## Problem Statement

`session/redact` hides a `<private>` span that lies inside another, or one that is never closed, only in part. Plan review had the same fault and now refuses to send such a text; capture can not refuse.

**Impact:** Text that a user marked private can be stored and embedded.

## Steps

### 1: Reproduce

Failing tests: a span inside a span, a span that is never closed, a closing tag alone.

### 2: Mask the whole

From the first opening tag to the closing tag that pairs with it, and to the end of the text when none does.

### 3: Protocol and guide

What the masking does with tags that do not pair up.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] [MANUAL] Nothing between the first opening tag and its closing tag, or the end of the text when none closes it, is stored

## Files

- `mind-palace/session/redact/`

## Work Log

### 2026-12-28T16:15:07.172Z - Started on 2026-12-28 by an Opus agent on branch fix/0346-private-span-masking, from main at 1a87126d (clued v1.2.88). The lead reviews, pushes and opens the pull request.

### 2026-12-28T16:49:20.671Z - Built by an Opus agent and reviewed by the lead; commit bb98a576 on fix/0346-private-span-masking, pull request 207. A span runs from the first opening tag to the closing tag that pairs with it, and to the end of the text when none closes it; a closing tag alone is text. One reader, cutPrivate, serves capture, memory (StripPrivate) and plan review (PrivateTexts). Measured cost: a text that only names the opening tag loses everything after it; in this repository 22 files mask differently with redaction on (code sync keeps 118 KB of PROTOCOL.md's 453 KB, before 367 KB). Robbie confirmed the rule on 2026-12-28 in the question dialog, with these numbers: to the end of the text. Three other ways for marked or secret text to reach the store were found and filed: 0352-ws5 (file-history backups are stored without masking), 0353-4bq (links are read from a command before masking), 0354-he4 (a span over several strings of one record).

### 2026-12-28T16:59:32.372Z - Merged on 2026-12-28 as 3881a2b8, pull request 207, after all 19 checks passed. Criteria: go test -race ./session/... passed on the agent's machine and in CI; the new tests show for every sequence of up to 7 parts, and through the store wrapper (title, hook event, transcript line with its original text, subagent line, blob), that nothing between the first opening tag and its closing tag, or the end of the text, is stored.

### 2026-12-28T17:45:48.174Z - Released in clued v1.2.90.
