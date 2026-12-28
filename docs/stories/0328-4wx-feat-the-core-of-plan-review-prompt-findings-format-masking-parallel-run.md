---
id: 0328-4wx
title: 'The core of plan review: prompt, findings format, masking, parallel run'
purpose: Every reviewer gets the same masked text and answers in the same format.
type: feat
status: complete
priority: "3"
effort: L
created: "2026-12-27T20:20:22.495Z"
updated: "2026-12-28T14:50:28.713Z"
started: "2026-12-27T20:31:56.570Z"
completed: "2026-12-27T20:48:07.806Z"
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
      - mind-palace/kind/kind.go
      - mind-palace/planreview/findings.schema.json
      - mind-palace/planreview/mask.go
      - mind-palace/planreview/planreview.go
      - mind-palace/planreview/planreview_test.go
      - mind-palace/planreview/prompt.md
  plans:
    - ["0069-8a8", "included", ["2.1"]]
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

# The core of plan review: prompt, findings format, masking, parallel run

## Problem Statement

Nothing in clued asks another model to judge a plan.

**Impact:** The model that wrote a design is the only one that judges it.

## Steps

### 1: Tests first

With fake reviewers: failure, timeout, refusal, invalid answer, masking, order.

### 2: Prompt and schema

Embedded files; a schema that the strict modes of all providers accept.

### 3: Run

Start all reviewers together, keep each result, map errors to a status and a reason.

### 4: Kind flag

`Reviewable`, set for plans.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview ./kind`
- [x] One failing reviewer never loses the review of another
- [x] A credential, a `<private>` span and a match of the user's own pattern do not reach a reviewer

## Files

- `mind-palace/kind/kind.go`
- `mind-palace/planreview/findings.schema.json`
- `mind-palace/planreview/mask.go`
- `mind-palace/planreview/planreview.go`
- `mind-palace/planreview/planreview_test.go`
- `mind-palace/planreview/prompt.md`

## Work Log

### 2026-12-27T20:45:47.434Z - Plan 0069-8a8 section 2.1, steps 1 to 4 are implemented and tested in the worktree, not committed: mind-palace/planreview (prompt, schema, masking, parallel run) and kind.Reviewable. Run returns (Result, error) instead of the plan's Result, because an invalid masking pattern has to stop the run before anyone is contacted.

### 2026-12-27T20:48:05.108Z - Reviewed by the lead and committed as a70d66c5 on the local branch feat/0328-plan-review-core (not pushed). Checked again: gofmt, go vet (also GOOS=windows) and go test -race ./planreview ./kind pass. Differences from the plan: Run returns (Result, error) so that an invalid masking pattern stops the run; usage is left out when no tokens were reported; the marker around focus and plan is numbered so that a plan can not end its own section. Open for later stories: a cost per review needs a field that the command layer fills (plan 3.2 step 5), and nested private spans leak their tail in session/redact.

### 2026-12-27T21:56:59.121Z - After the story closed (6f82717b, 699b5050, 65493ff6, 95927b1b, c7470b37 on feat/0069-plan-review): a plan or focus whose private tags do not pair up is not sent, because session/redact masks a nested or unclosed span only in part; a reviewer's answer is masked against the private spans too, with Unicode spaces between words; an answer that did not fit the format is written out again from its decoded and masked JSON values, and other text is shown only when masking before and after decoding its escapes agree. This finds a quote as it stands, not a part of a private line or a secret in another form.

### 2026-12-28T14:50:28.713Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
