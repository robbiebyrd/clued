---
id: 0351-2hr
title: A plan review that outlasts the agent's shell loses the reviews that had finished
purpose: A review that finished is kept when the command is cut short.
type: impr
status: complete
priority: "4"
effort: M
created: "2026-12-28T15:59:02.551Z"
updated: "2026-12-28T17:45:54.476Z"
started: "2026-12-28T16:24:39.325Z"
completed: "2026-12-28T17:30:27.869Z"
tags:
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
      - mind-palace/planreview/planreview.go
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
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

# A plan review that outlasts the agent's shell loses the reviews that had finished

## Problem Statement

`plan review` prints one result when its slowest reviewer has ended. The Gemini API has 15 minutes; an agent's shell often allows 10 in the foreground. The skill tells the agent to raise its shell's limit or to run the command in the background, which not every agent can do. Named by claude in the real review of design 0043-r7l on 2026-12-28.

**Impact:** When the shell ends the command, the reviews that had finished, and were paid for, are lost with the one that was still running.

## Steps

### 1: Decide

A result file per run that each review is written to as it finishes, with a way to read a run; or a cap on the whole run below the shortest shell limit, with the results so far.

### 2: Tests first

A run that is ended from outside while one reviewer still runs leaves the finished reviews readable, masked as the result is.

### 3: Build

In `planreview` and the command. What is written is the masked review, never the prompt or a key, and the file is removed when it has been read or after a time.

### 4: Skill and protocol

The skill reads the results of a run that was cut short; PROTOCOL.md has the new entrypoint.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview ./cli ./plugin`
- [x] VERIFY: A test shows that after a run is ended from outside, the reviews that had finished can still be read

## Files

- `mind-palace/planreview/planreview.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`

## Work Log

### 2026-12-28T16:24:43.526Z - Step 1, decided by Robbie on 2026-12-28 in the question dialog: a result file per run. Each masked review is written to a file in clued's data folder (mode 0600) as it finishes, a new flag reads a run's results, and the file is removed once read or after a day; never the prompt or a key. Started by an Opus agent on branch feat/0351-review-run-results, from main at 1a87126d (clued v1.2.88); the lead reviews, pushes and opens the pull request.

### 2026-12-28T16:49:28.762Z - Built by an Opus agent; commit 20f4d685 on feat/0351-review-run-results, not pushed yet: it is merged with 0350-qn3 first, whose rule (every send needs --expect) changes three of its tests. Each masked review is written to plan-reviews/<64 hex digits>.json in the data folder as it finishes (folder 0700, file 0600, written whole and renamed under a lock); the file holds what the result would print and never the prompt or a key. plan review <id> --results <digest> prints the reviews that are in, with ended and unfinished, and contacts nobody. The command removes its file when it has printed its result; --results removes it when the run has ended; files older than a day are swept. SIGINT, SIGTERM and SIGHUP end the reviewers and write the last state; after SIGKILL the finished reviews stay and the others show as stopped once their limit plus a minute has passed. Uninstall removes the folder.

### 2026-12-28T17:09:55.591Z - Rebased by its agent onto the two commits of 0350-qn3 (commit c0596d9e, not pushed): every send in its tests does a dry run first, the file is written after the repository's folder has become <repository> in a review, and a test shows that the file holds no folder path, repository_path, provider, gateway, prompt, focus or key. --results works without --expect and --reviewer and is refused together with either. It waits for the last commit of 0350-qn3.

### 2026-12-28T17:23:32.924Z - Rebased onto main after 0350-qn3 merged (commit e93cb3ed), pull request 214. On the lead's machine, on top of the last commit of 0350-qn3: gofmt, go vet for Linux and Windows and go build clean, and go test -race -count=1 ./planreview ./cli ./plugin passed (185 s, 85 s, 198 s). The file is written after Review.mask, which hides the repository's folder and cuts the reason.

### 2026-12-28T17:30:27.258Z - Merged on 2026-12-28 as 17b00cc2, pull request 214, after all 19 checks passed. Criteria: go test -race ./planreview ./cli ./plugin passed on the agent's machine, on the lead's, and in CI; the tests of runfile_test.go and cli/plan_review_results_test.go show that after a run is ended from outside (a signal, or the process killed) the reviews that had finished are read with --results. Tried by the lead with the built binary on design 0043-r7l, with nobody contacted: a dry run with two reviewers shows its recipients and a digest; one with --repository shows repository_path and another digest; one without a reviewer shows no digest; a send without --expect is exit 2, a send with another digest exit 9, --results of no run exit 4, --results with --reviewer exit 2. What only a person can check (a real run ended from outside, Windows) is on 0285-bbw.

### 2026-12-28T17:45:54.475Z - Released in clued v1.2.92.
