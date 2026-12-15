---
id: 0131-1jh
title: Git and gh probes that report failure
purpose: A failed check must not look like an empty answer.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-15T19:16:27.939Z"
updated: "2026-12-15T19:29:59.628Z"
started: "2026-12-15T19:25:02.487Z"
completed: "2026-12-15T19:29:59.628Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 2
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/gitprobe/gitprobe.go
      - mind-palace/collect/ghprobe/ghprobe.go
      - mind-palace/collect/gitprobe/gitprobe_test.go
      - mind-palace/collect/ghprobe/ghprobe_test.go
  stories:
    - ["0130-9ob", "depends"]
  plans:
    - ["0014-tqk", "included", ["1.2"]]
    - ["0013-r1f", "included"]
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

# Git and gh probes that report failure

## Problem Statement

`PRForBranch` answers `none` when gh fails, and the git probes answer an empty string on any error, so a failure reads as "there is no PR" or "no changes".

This is section 1.2 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

gitprobe, in a real temporary repository: `TestCommits` (subject containing `|` and a tab survives; newest first; n respected), `TestChanged` (a path with a space and a renamed file are each one entry), `TestErrorsAreReported` (outside a repository every method returns `ErrNotRepo`; with a cancelled context the error is not `ErrNotRepo`). ghprobe, with the fake runner: `TestOpenPR` (one PR; none gives `nil, nil`), `TestOpenPRNotSetUp` (binary missing, exit code 4, and stderr naming no git remote for GitHub each give `ErrNotSetUp`), `TestOpenPRFailure` (exit code 1 and a deadline give an error that is not `ErrNotSetUp`).

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/gitprobe/ ./collect/ghprobe/`

### 3: Implement the methods

Log format `%h%x1f%s%x1f%an%x1f%aI`. Status is `git status --porcelain -z` with `GIT_OPTIONAL_LOCKS=0`, so clued never rewrites the index; pass it as `git --no-optional-locks`. PR fields: `number,title,url,state,isDraft`. The existing text methods stay as they are.

### 4: Run the tests and see them pass

`go test -race ./collect/gitprobe/ ./collect/ghprobe/`

### 5: Commit

`git commit -s -m "probes: git and gh answers that report failure"`

## Acceptance Criteria

- [x] gh missing, gh logged out and no GitHub remote give `ErrNotSetUp`; a timeout or another failure does not
- [x] Outside a repository the git methods give `ErrNotRepo`; a cancelled context does not
- [x] The existing single probes print what they printed before
- [x] VERIFY: `cd mind-palace && go test -race ./collect/gitprobe/ ./collect/ghprobe/`

## Files

- `mind-palace/collect/gitprobe/gitprobe.go` - changed
- `mind-palace/collect/ghprobe/ghprobe.go` - changed
- `mind-palace/collect/gitprobe/gitprobe_test.go` - tests
- `mind-palace/collect/ghprobe/ghprobe_test.go` - tests

## Work Log
