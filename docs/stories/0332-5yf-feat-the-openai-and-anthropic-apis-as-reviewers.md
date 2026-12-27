---
id: 0332-5yf
title: The OpenAI and Anthropic APIs as reviewers
purpose: A review works with only an API key.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-27T20:20:33.268Z"
updated: "2026-12-27T20:20:33.268Z"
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
      - mind-palace/planreview/anthropic.go
      - mind-palace/planreview/anthropic_test.go
      - mind-palace/planreview/openai.go
      - mind-palace/planreview/openai_test.go
  stories:
    - ["0328-4wx", "depends"]
    - ["0329-chv", "depends"]
  plans:
    - ["0069-8a8", "included", ["3.2"]]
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

# The OpenAI and Anthropic APIs as reviewers

## Problem Statement

Without a CLI there is no reviewer.

**Impact:** Users without Codex or Claude Code get no second opinion.

## Steps

### 1: Tests first

`httptest` servers for each kind of answer and failure.

### 2: OpenAI

The Responses API with a strict schema and `store: false`.

### 3: Anthropic

The Messages API with `output_config.format`.

### 4: Usage

Tokens, and a cost for models with a known price.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview`
- [ ] No error text holds the key or the request
- [ ] A refusal and an answer cut off by the token limit are reported as such

## Files

- `mind-palace/planreview/anthropic.go`
- `mind-palace/planreview/anthropic_test.go`
- `mind-palace/planreview/openai.go`
- `mind-palace/planreview/openai_test.go`

## Work Log
