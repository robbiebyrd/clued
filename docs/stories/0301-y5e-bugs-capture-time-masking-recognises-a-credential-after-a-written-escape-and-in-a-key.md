---
id: 0301-y5e
title: Capture-time masking recognises a credential after a written escape and in a key
purpose: redactAtCapture and exports mask what search text masks
type: bugs
status: complete
priority: "2"
created: "2026-12-23T17:15:01.258Z"
updated: "2026-12-23T18:26:29.518Z"
started: "2026-12-23T17:15:06.891Z"
completed: "2026-12-23T18:26:29.518Z"
tags:
  - privacy
  - codex
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 138: https://github.com/robbiebyrd/clued/pull/138
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Capture-time masking recognises a credential after a written escape and in a key

## Problem Statement

`session/redact` has its own copy of the credential patterns, without the rule that 0300-1kl added. A Codex call holds its arguments as JSON text, so a credential after an escaped line break is not masked at capture or in an export. `Redactor.Value` also leaves the keys of an object alone.

**Impact:** Codex capture is not switched on yet, so this must be right before 0223-pzk. For Claude Code it concerns only JSON or programs held inside a text.

## Steps

### 1: Failing tests

A credential after each kind of escape, in JSON held in a text, in a script, and in a key, for a line, a hook event and an export.

### 2: Recognise it

The built-in patterns accept a credential right after a written escape, and keys are masked. Text without a credential does not change.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/redact ./session/export`: a credential after an escape or in a key is masked at capture and in an export; other text is unchanged
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T17:26:17.308Z - To correct before the pull request: giving masked keys that collide a number must not take quadratic time on an object with thousands of them; remember the next number for each name.

### 2026-12-23T18:26:27.013Z - Merged in PR 138. Capture and exports mask a credential after a written escape and in a field name; colliding names are numbered in linear time. Two reviews; private spans are now masked in one pass, and a percent code counts only when it holds a digit. The full race suite passes on top of main.
