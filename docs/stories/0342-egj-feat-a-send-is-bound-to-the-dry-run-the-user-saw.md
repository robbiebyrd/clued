---
id: 0342-egj
title: A send is bound to the dry run the user saw
purpose: What is sent is what was shown.
type: feat
status: complete
priority: "2"
effort: S
created: "2026-12-28T14:47:16.768Z"
updated: "2026-12-28T16:11:54.022Z"
started: "2026-12-28T14:47:56.975Z"
completed: "2026-12-28T16:03:39.514Z"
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
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
  stories:
    - ["0330-6h0", "depends"]
    - ["0333-1k8", "depends"]
  plans:
    - ["0069-8a8", "included", ["7.4"]]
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

# A send is bound to the dry run the user saw

## Problem Statement

The skill shows a dry run, the user says yes, and the command reads the plan again. An edit in between is sent unseen.

**Impact:** The user's yes covers a text that may no longer be the one that leaves the machine.

## Steps

### 1: Tests first

The same plan and focus give the same digest; a changed plan, focus or masking rule gives another. With `--expect` and another text no reviewer is contacted and the error quotes no text.

### 2: The digest

Of exactly the text that is sent; in the dry run and in the result.

### 3: The skill

Always passes the dry run's digest in `--expect`.

### 4: Protocol

In the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview ./cli`
- [x] [MANUAL] With `--expect` and a changed text no reviewer is contacted

## Files

- `mind-palace/planreview/planreview.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`

## Work Log

### 2026-12-28T15:05:01.486Z - Built by an Opus agent and reviewed by the lead; on feat/0069-plan-review as 28541dfc. The dry run and the result carry digest, sha256: with 64 hex digits, of the final masked prompt. plan review --expect compares before any reviewer is checked or started; another text is a Conflict (exit 9) that quotes nothing, and an empty or malformed value, or one beside --dry-run, is a BadRequest (exit 2). The skill always passes the dry run's digest and shows the new dry run after a refusal. The digest covers the text, not which reviewers are asked or which files a CLI reviewer opens. Where prompts of one run differ it is the hash of the sorted distinct digests. The race tests of planreview and cli and the skill tests pass.

### 2026-12-28T15:38:55.293Z - 2026-12-28: the manual check of a live skill session (the skill always passes the dry run's digest) moved to 0285-bbw, as Robbie asked. The skill's text says so, under Digest.

### 2026-12-28T15:57:55.413Z - Verified on feat/0069-plan-review at 5c7f1c40, which is pushed to pull request 202: gofmt, go vet for Linux and Windows, go build, and go test -race ./... with the MongoDB suites, 126 packages ok and none failed. Criteria: go test -race ./planreview ./cli passes; TestRunSendsOnlyTheExpectedText shows that no reviewer is checked or started with another digest, and with the final program a send of design 0043-r7l with a wrong digest ended with Conflict, exit 9, and contacted nobody, while the send with the digest of the dry run went out. Open point from the real review, which all three reviewers named: the digest binds the text, and through it whether the repository can be read, but not the list of reviewers or --unconfined, and --expect is optional. That is a decision for the design and gets a story of its own.

### 2026-12-28T16:03:45.557Z - Merged on 2026-12-28 as cb4e9260, pull request 202, after all 19 checks passed. The release that follows carries it.

### 2026-12-28T16:11:54.022Z - Released in clued v1.2.88 on 2026-12-28.
