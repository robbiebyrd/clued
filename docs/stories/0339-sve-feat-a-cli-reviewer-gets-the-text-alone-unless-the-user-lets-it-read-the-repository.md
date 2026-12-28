---
id: 0339-sve
title: A CLI reviewer gets the text alone unless the user lets it read the repository
purpose: Masking protects a design from a CLI reviewer as it does from an API reviewer.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-28T14:47:11.528Z"
updated: "2026-12-28T16:11:51.853Z"
started: "2026-12-28T14:47:54.537Z"
completed: "2026-12-28T16:03:34.042Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./planreview ./cli`
- [x] [MANUAL] Without `--repository` a CLI reviewer starts in an empty folder that is gone afterwards

## Files

- `mind-palace/planreview/planreview.go`
- `mind-palace/planreview/codex.go`
- `mind-palace/planreview/claude.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`
- `docs/plans-and-stories.md`

## Work Log

### 2026-12-28T15:18:44.585Z - Built by an Opus agent on feat/0339-cli-reviewer-reach (c7aef2d1) and reviewed by the lead; combined with the digest, the time limits and Antigravity on feat/0069-plan-review (local, not pushed yet). A reviewer of kind cli starts in a new empty folder of mode 0700 that is removed afterwards; plan review --repository starts codex and claude in the repository for that one run, and no config key or variable does the same. The result and the dry run carry repository, and the prompt says which case it is. Codex gets -C with the folder it starts in. The skill asks for the repository apart from the send. When combining, two start-folder tests learned that antigravity never starts in the repository, with or without the flag. Step 5 stays open: the guides still have to say that for antigravity the flag opens nothing, and the full suite has to pass on the combined branch.

### 2026-12-28T15:38:54.040Z - 2026-12-28: the manual check of a live skill session (the skill asks for the repository apart from the send, and no answer is no) moved to 0285-bbw, as Robbie asked. The skill's text says so, in the section on the repository.

### 2026-12-28T15:57:53.389Z - Verified on feat/0069-plan-review at 5c7f1c40, which is pushed to pull request 202: gofmt, go vet for Linux and Windows, go build, and go test -race ./... with the MongoDB suites, 126 packages ok and none failed. Criteria: go test -race ./planreview ./cli passes; TestCLIStartsInAnEmptyFolder shows the empty folder of mode 0700 that is gone afterwards for codex, claude and antigravity, also after a failure and a timeout, and the real review of 2026-12-28 ran from it with repository false in the result.

### 2026-12-28T16:03:43.588Z - Merged on 2026-12-28 as cb4e9260, pull request 202, after all 19 checks passed. The release that follows carries it.

### 2026-12-28T16:11:51.852Z - Released in clued v1.2.88 on 2026-12-28.
