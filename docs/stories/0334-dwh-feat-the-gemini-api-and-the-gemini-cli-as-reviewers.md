---
id: 0334-dwh
title: The Gemini API and the Gemini CLI as reviewers
purpose: Google's models can review a design.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-27T20:20:39.456Z"
updated: "2026-12-28T14:50:18.416Z"
started: "2026-12-27T21:03:43.218Z"
completed: "2026-12-28T14:50:18.416Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: rejected
  "4":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./planreview`
- [x] The notice is shown before the first use of the Gemini API

## Files

- `mind-palace/planreview/gemini.go`
- `mind-palace/planreview/gemini_test.go`
- `mind-palace/planreview/geminicli.go`
- `mind-palace/planreview/geminicli_test.go`

## Work Log

### 2026-12-27T21:02:09.079Z - Started with the Gemini API half only. The Gemini CLI was not installed where the try-out (0327) ran, so the gemini-cli adapter waits for a try-out on a machine that has it; its questions are at the end of mind-palace/planreview/testdata/README.md.

### 2026-12-27T21:07:45.608Z - Built the gemini reviewer in planreview (Interactions API, default model gemini-4-neon, a notice about the unpaid tier) and added it to the shared API tests; the Gemini CLI half was not started. gofmt, vet (also for Windows) and the race tests of planreview and kind pass, against fake servers only. Open: no real call was made because there is no key here, and Google does not document the errors for a wrong key with HTTP 400 or for a prompt over the context window, so both are recognised by message texts seen in forum posts.

### 2026-12-27T21:11:33.843Z - The Gemini API half is reviewed by the lead and committed; on the local branch feat/0069-plan-review as 6ac69dc9 (not pushed). The request and response shapes were checked against Google's documentation a second time by the lead. Open for the real review (0337): the default model gemini-4-neon is not on the unpaid tier, so which error an unpaid key gets is unknown; Google advises 15 minutes for hard prompts and the limit is 5; clued's price table has no Gemini model, so no cost is shown; the path is v1beta though Google also serves v1. The Gemini CLI half still waits for a machine that has the CLI.

### 2026-12-28T14:50:09.548Z - The Gemini CLI half is dropped: the user said on 2026-12-28 that Antigravity is enough beside the Gemini API. Step 3 is skipped, and story 0343-9tu takes the reserved name gemini-cli out. The race tests of planreview pass on feat/0069-plan-review with main merged in (e6db7d3a), in the full suite with the MongoDB suites. The work is on pull request 202. Still open for a real call (0337): no Gemini key was at hand.
