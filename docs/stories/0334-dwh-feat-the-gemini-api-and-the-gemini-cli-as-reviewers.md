---
id: 0334-dwh
title: The Gemini API and the Gemini CLI as reviewers
purpose: Google's models can review a design.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-27T20:20:39.456Z"
updated: "2026-12-27T20:20:39.456Z"
tags:
  - plans
  - review
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/gemini.go
      - mind-palace/planreview/gemini_test.go
      - mind-palace/planreview/geminicli.go
      - mind-palace/planreview/geminicli_test.go
  stories:
    - ["0331-5jm", "depends"]
    - ["0332-5yf", "depends"]
  plans:
    - ["0069-8a8", "included", ["5.1"]]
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

# The Gemini API and the Gemini CLI as reviewers

## Problem Statement

Gemini was asked for and is not a reviewer yet.

**Impact:** Users with a Gemini key or licence can not use it.

## Steps

### 1: Tests first

The failure cases of the other adapters.

### 2: Gemini API

The Interactions API with a schema; choose the default model from Google's page.

### 3: Gemini CLI

Read-only, answer checked against the schema.

### 4: Notice

What Google may do with text on the unpaid tier.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview`
- [ ] The notice is shown before the first use of the Gemini API

## Files

- `mind-palace/planreview/gemini.go`
- `mind-palace/planreview/gemini_test.go`
- `mind-palace/planreview/geminicli.go`
- `mind-palace/planreview/geminicli_test.go`

## Work Log
