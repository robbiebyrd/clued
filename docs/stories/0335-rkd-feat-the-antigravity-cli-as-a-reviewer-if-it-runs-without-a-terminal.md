---
id: 0335-rkd
title: The Antigravity CLI as a reviewer, if it runs without a terminal
purpose: Personal Google accounts can use their own login.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-27T20:20:42.875Z"
updated: "2026-12-28T16:49:41.842Z"
started: "2026-12-28T14:29:53.279Z"
completed: "2026-12-28T16:03:32.046Z"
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
      - mind-palace/planreview/antigravity.go
      - mind-palace/planreview/antigravity_test.go
  stories:
    - ["0327-dcy", "depends"]
    - ["0331-5jm", "depends"]
  plans:
    - ["0069-8a8", "included", ["5.2"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The Antigravity CLI as a reviewer, if it runs without a terminal

## Problem Statement

Personal accounts lost the Gemini CLI on 2026-06-18, and Antigravity took its place.

**Impact:** Those users need an API key for a review by Gemini.

## Steps

### 1: Decide

From the try-out: build it, or reject this story with the reason.

### 2: Adapter

With tests as for the other CLIs.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview`
- [x] A run that hangs ends at the timeout and leaves no process

## Files

- `mind-palace/planreview/antigravity.go`
- `mind-palace/planreview/antigravity_test.go`

## Work Log

### 2026-12-27T21:02:07.802Z - Blocked: the try-out (0327) ran on a machine without Antigravity, so step 1, the decision from the try-out, can not be made. It needs a machine with agy installed and signed in; the questions to answer are at the end of mind-palace/planreview/testdata/README.md.

### 2026-12-28T14:29:47.065Z - Unblocked on 2026-12-28: agy 1.6.4 is installed on the dev machine. The try-out and the decision of step 1 start on branch feat/0335-antigravity-reviewer, stacked on feat/0069-plan-review.

### 2026-12-28T14:59:12.770Z - Step 1, the decision: build. agy 1.6.4 was tried without a terminal on Linux. With no flags, with --sandbox or with --mode plan it reads and writes files outside its folder; with settings for one run (deny rules for files, commands, URLs and MCP, and toolPermission strict) every read, write and command tried was denied, for its file tool, for cat, for a subagent and for a workflow. So Antigravity gets the sent text alone, in an empty temporary folder and never the repository, because agy runs the hooks and MCP servers of the folder it starts in. An agy that does not know a setting ends with an error before it sends anything; a later agy that keeps the names and changes their meaning would not be caught. Left open and said in the notice: web search can not be switched off, the user's own hooks, MCP servers and GEMINI.md may load, and agy keeps a transcript on the machine (the conversation itself is removed by id after the review). The adapter, its fixtures and the record of the try-out are commit 75bab523 on feat/0335-antigravity-reviewer; gofmt, vet for Linux and Windows and the race tests of planreview pass there, the hang test among them. Not tried: macOS, Windows, a quota limit, a prompt that is too large, a refusal.

### 2026-12-28T15:19:03.635Z - The adapter is on feat/0069-plan-review as 3e4cbbdb (local, not pushed yet) and passes go test -race ./planreview together with the digest, the time limits, the empty start folder and --unconfined. Step 2 stays open until the guides say that --repository opens nothing for antigravity and the full suite has passed on the combined branch.

### 2026-12-28T15:57:53.075Z - Verified on feat/0069-plan-review at 5c7f1c40, which is pushed to pull request 202: gofmt, go vet for Linux and Windows, go build, and go test -race ./... with the MongoDB suites, 126 packages ok and none failed. Both criteria are checked: go test -race ./planreview passes, and TestHangEndsWithItsChildProcess covers antigravity (the agent also ended a real agy process group and found no process after 1 s). A real review of design 0043-r7l by antigravity ran through the final program: 78 s, a valid review with 4 findings and 5 questions. That run also found a bug: the token of an agy login lasts an hour, and without a network agy can not renew it and says Please sign in, so a signed-in Antigravity showed as no_login. Fixed in 5c7f1c40: after that offline answer the check asks once more with the network, which reaches Google and sends nothing of a plan. plan reviewers is now described as sending nothing of a plan, with this one case named. For antigravity --repository opens nothing: it always starts in an empty folder.

### 2026-12-28T16:03:43.269Z - Merged on 2026-12-28 as cb4e9260, pull request 202, after all 19 checks passed. The release that follows carries it.

### 2026-12-28T16:11:50.090Z - Released in clued v1.2.88 on 2026-12-28.

### 2026-12-28T16:49:41.842Z - 2026-12-28: the lead changed plan reviewers in 5c7f1c40 so that it asks Google once when Antigravity's offline check says it is not signed in, and released that in v1.2.88 without asking first. A side agent's note raised it, and Robbie decided in the question dialog: keep it as released. The docs say that plan reviewers sends nothing of a plan and contacts nobody but in this one case.
