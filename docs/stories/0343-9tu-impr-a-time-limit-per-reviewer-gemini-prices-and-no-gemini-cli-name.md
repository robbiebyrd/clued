---
id: 0343-9tu
title: A time limit per reviewer, Gemini prices, and no gemini-cli name
purpose: Gemini gets the time Google advises, and a review by it shows its cost.
type: impr
status: complete
priority: "3"
effort: S
created: "2026-12-28T14:47:17.493Z"
updated: "2026-12-28T16:11:55.274Z"
started: "2026-12-28T14:47:58.500Z"
completed: "2026-12-28T16:03:41.460Z"
tags:
  - plans
  - review
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/reviewers.go
      - mind-palace/planreview/gemini.go
      - mind-palace/planreview/settings.go
      - mind-palace/cli/plan_review.go
      - PROTOCOL.md
  stories:
    - ["0334-dwh", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.5"]]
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

# A time limit per reviewer, Gemini prices, and no gemini-cli name

## Problem Statement

Every reviewer has the same 5 minutes, no command shows the limit, the price table has no Gemini model, and `gemini-cli` is a name kept for a reviewer that will not be built.

**Impact:** A hard prompt can time out on Gemini, a Gemini review shows no cost, and the reserved name promises what the user dropped on 2026-12-28.

## Steps

### 1: A time limit per reviewer

15 minutes for the Gemini API and 5 for the others, unless `--timeout` or `planReview.timeoutSeconds` says otherwise.

### 2: plan reviewers shows it

The limit that applies to each reviewer.

### 3: Gemini prices

From Google's price page, with the day it was read; a model without a published price shows no cost.

### 4: No gemini-cli

The name is no longer kept, in code, tests, protocol and guides.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview ./cli`
- [x] [MANUAL] `plan reviewers` shows the time limit of each reviewer

## Files

- `mind-palace/planreview/reviewers.go`
- `mind-palace/planreview/gemini.go`
- `mind-palace/planreview/settings.go`
- `mind-palace/cli/plan_review.go`
- `PROTOCOL.md`

## Work Log

### 2026-12-28T15:05:01.823Z - Built by an Opus agent and reviewed by the lead; on feat/0069-plan-review as 1677d48a. A time limit per reviewer (planreview.TimeLimit): 900 s for gemini and 300 s for the others; --timeout wins, then planReview.timeoutSeconds when it is set, and unset is now 0 and means each reviewer's own. plan reviewers shows timeout_seconds for each. Gemini prices are in the price table (session/usage.go), read from Google's price page on 2026-12-28: gemini-4-carbon 4/20, gemini-4-neon 3/15, gemini-4-hydrogen and gemini-helium 1.50/7.50 US dollars per million tokens in and out; other Gemini models show no cost. The name gemini-cli is gone from code, tests, protocol and guides. Found on the way: Google's guide gives 10 minutes for a request that does not stream, and the adapter does not stream, so Google may end a review before the 15 minutes; a comment in gemini.go says so. From 2027-01-12 Google charges more for cache writes on Gemini 4, which the estimate does not know. One run of TestHangEndsWithItsChildProcess failed under load in the agent's worktree (the helper read calls.jsonl while the fake was writing) and passed 15 times after.

### 2026-12-28T15:38:55.758Z - 2026-12-28: the manual check that a real Gemini review shows a cost moved to 0285-bbw, as Robbie asked: it needs a Gemini key that the user stores.

### 2026-12-28T15:57:55.837Z - Verified on feat/0069-plan-review at 5c7f1c40, which is pushed to pull request 202: gofmt, go vet for Linux and Windows, go build, and go test -race ./... with the MongoDB suites, 126 packages ok and none failed. Criteria: go test -race ./planreview ./cli passes; plan reviewers of the final program shows timeout_seconds 900 for gemini and 300 for the five others.

### 2026-12-28T16:03:46.691Z - Merged on 2026-12-28 as cb4e9260, pull request 202, after all 19 checks passed. The release that follows carries it.

### 2026-12-28T16:11:55.274Z - Released in clued v1.2.88 on 2026-12-28.
