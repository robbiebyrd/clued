---
id: 0339-sve
title: A CLI reviewer gets the text alone unless the user lets it read the repository
purpose: Masking protects a design from a CLI reviewer as it does from an API reviewer.
type: feat
status: in_progress
priority: "2"
effort: M
created: "2026-12-28T14:47:11.528Z"
updated: "2026-12-28T14:47:54.537Z"
started: "2026-12-28T14:47:54.537Z"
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
      - mind-palace/planreview/planreview.go
      - mind-palace/planreview/codex.go
      - mind-palace/planreview/claude.go
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
      - docs/plans-and-stories.md
  stories:
    - ["0331-5jm", "depends"]
    - ["0333-1k8", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
---

# A CLI reviewer gets the text alone unless the user lets it read the repository

## Problem Statement

Codex and Claude Code start in the repository, where they can open the unmasked plan file and files that git ignores, such as a .env.

**Impact:** Masking and private spans hold only for an API reviewer. Both reviewers of design 0043-r7l called this a blocker, and the user decided on 2026-12-28 that the text alone is the default.

## Steps

### 1: Tests first

Without the flag a CLI reviewer starts in a new empty folder of mode 0700 that is removed afterwards, also after a timeout; with it, in the repository. Codex's profile and its try grant the folder it starts in.

### 2: The flag

`plan review --repository`, for one run; no setting turns it on. The result and the dry run say which it was, and the prompt tells the reviewer.

### 3: Notices

Each CLI reviewer's notice says what it can read in each case.

### 4: The skill

Asks apart from the send whether a CLI reviewer may read the repository, says what that opens, and takes no answer as no.

### 5: Guides and protocol

In the same commit as the flag.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview ./cli`
- [ ] [MANUAL] Without `--repository` a CLI reviewer starts in an empty folder that is gone afterwards
- [ ] [MANUAL] The skill asks for the repository apart from the send, and no answer is no

## Files

- `mind-palace/planreview/planreview.go`
- `mind-palace/planreview/codex.go`
- `mind-palace/planreview/claude.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`
- `docs/plans-and-stories.md`

## Work Log
