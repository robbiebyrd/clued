---
id: 0346-4b9
title: Session capture masks a nested or unclosed private span only in part
purpose: What a user marks private is not stored.
type: bugs
status: pending
priority: "2"
effort: M
created: "2026-12-28T14:47:20.783Z"
updated: "2026-12-28T14:47:20.783Z"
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
    status: pending
  "2":
    status: pending
  "3":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./session/...`
- [ ] [MANUAL] Nothing between the first opening tag and its closing tag, or the end of the text when none closes it, is stored

## Files

- `mind-palace/session/redact/`

## Work Log
