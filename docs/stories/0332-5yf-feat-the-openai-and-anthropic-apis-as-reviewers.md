---
id: 0332-5yf
title: The OpenAI and Anthropic APIs as reviewers
purpose: A review works with only an API key.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-27T20:20:33.268Z"
updated: "2026-12-28T14:50:31.693Z"
started: "2026-12-27T20:52:01.003Z"
completed: "2026-12-27T21:01:26.415Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./planreview`
- [x] No error text holds the key or the request
- [x] A refusal and an answer cut off by the token limit are reported as such

## Files

- `mind-palace/planreview/anthropic.go`
- `mind-palace/planreview/anthropic_test.go`
- `mind-palace/planreview/openai.go`
- `mind-palace/planreview/openai_test.go`

## Work Log

### 2026-12-27T20:58:29.230Z - openai.go and anthropic.go are written with httptest tests (steps 1 to 3; tokens of step 4): gpt-6.3-astra and claude-opus-5-6 confirmed on the providers' model pages. Anthropic's stop_reason can also be schema_enforcement_failed (asked again) and model_context_window_exceeded (too large), which the design does not name.

### 2026-12-27T21:01:22.480Z - Reviewed by the lead and committed; on the local branch feat/0069-plan-review as 2959e28b (not pushed). There the shared HTTP code moved to planreview/api.go, and both adapters map cached tokens to the cache counters of Usage (OpenAI counts them within input_tokens; field names checked in OpenAI's API reference on 2026-12-27). gofmt, go vet (also GOOS=windows) and go test -race ./planreview pass. No real API call was made: this machine has no key, so the first real request is story 0337. To watch there: requests are not streamed and use 64,000 output tokens at high (OpenAI) and medium (Anthropic) effort within the 5 minute limit, and Anthropic's troubleshooting page says a list can stop after its first item when an item ends in long free text, as a finding does with its suggestion.

### 2026-12-28T14:50:31.692Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
