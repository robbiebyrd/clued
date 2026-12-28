---
id: 0340-3o4
title: Codex is started without its confinement only by an explicit choice
purpose: A machine where the confinement can not be shown is told so, and the user decides.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-28T14:47:13.099Z"
updated: "2026-12-28T16:11:53.085Z"
started: "2026-12-28T14:47:55.971Z"
completed: "2026-12-28T16:03:36.061Z"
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
      - mind-palace/planreview/codex.go
      - mind-palace/planreview/reviewers.go
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
  stories:
    - ["0331-5jm", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.2"]]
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

# Codex is started without its confinement only by an explicit choice

## Problem Statement

Where the try of Codex's permission profile fails, Codex does not review at all, and `plan reviewers` still calls it ready. The try ran on Linux only.

**Impact:** On macOS and Windows Codex may be unusable as a reviewer without a reason shown beforehand. The user decided on 2026-12-28 for an explicit choice per run.

## Steps

### 1: Tests first

`plan reviewers` runs the try and reports `not_confined` with what to do. Without the flag Codex is not started there; with it, Codex starts with `--sandbox read-only` and the result carries a warning. Where the try holds, the flag changes nothing.

### 2: The flag

`plan review --unconfined`, for one run; no setting and no variable turns it on.

### 3: The skill

Never passes the flag by itself. When Codex is `not_confined` it says what that means and asks.

### 4: Guides and protocol

The new availability and the warning, in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview ./cli`
- [x] [MANUAL] `plan reviewers` reports Codex as `not_confined` where the try fails
- [x] [MANUAL] No setting or variable turns `--unconfined` on

## Files

- `mind-palace/planreview/codex.go`
- `mind-palace/planreview/reviewers.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`

## Work Log

### 2026-12-28T15:18:47.629Z - Built by an Opus agent on feat/0339-cli-reviewer-reach (1e51ec97) and reviewed by the lead; being combined on feat/0069-plan-review (local, not pushed yet). plan reviewers tries Codex's profile with codex sandbox, which asks no model, and reports not_confined with a fix that is a text and no command. plan review starts such a Codex only with --unconfined, for one run, with --sandbox read-only in place of the profile, and its review then carries a warning whatever its status. No setting or variable turns the flag on. The agent made one real call of this form (Reply with the word ok). Not observed: a machine where the try fails by itself; it was seen to fail only with settings that were wrong on purpose. Step 4 stays open until the protocol and guides are combined and the full suite passes.

### 2026-12-28T15:57:54.447Z - Verified on feat/0069-plan-review at 5c7f1c40, which is pushed to pull request 202: gofmt, go vet for Linux and Windows, go build, and go test -race ./... with the MongoDB suites, 126 packages ok and none failed. Criteria: go test -race ./planreview ./cli passes; plan reviewers reports codex as not_confined where the try fails, shown by the tests with a Codex whose try fails and seen by the agent with settings that were wrong on purpose (not seen: a machine where it fails by itself); only the flag --unconfined sets the option, read in the code: cli/plan_review.go is the one place, and planReview has no key for it.

### 2026-12-28T16:03:43.899Z - Merged on 2026-12-28 as cb4e9260, pull request 202, after all 19 checks passed. The release that follows carries it.

### 2026-12-28T16:11:53.085Z - Released in clued v1.2.88 on 2026-12-28.
