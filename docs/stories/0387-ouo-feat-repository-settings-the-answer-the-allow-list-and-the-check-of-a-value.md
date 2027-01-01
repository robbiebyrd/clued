---
id: 0387-ouo
title: 'Repository settings: the answer, the allow-list and the check of a value'
purpose: Clued and Clued Cloud share one definition of what a workspace and a project may set for a repository.
type: feat
status: complete
priority: "3"
effort: S
created: "2027-01-01T04:50:32.215Z"
updated: "2027-01-01T17:26:42.434Z"
started: "2027-01-01T16:27:28.084Z"
completed: "2027-01-01T17:26:42.434Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 1
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/reposettings/answer.go
      - mind-palace/session/reposettings/keys.go
      - mind-palace/session/reposettings/answer_test.go
      - mind-palace/session/reposettings/keys_test.go
  plans:
    - ["0072-bp4", "included", ["1.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Repository settings: the answer, the allow-list and the check of a value

## Problem Statement

Design 0071-ae5 lets a workspace and a project of Clued Cloud set thirteen keys of `config.json` for a repository. Nothing defines the route's answer, the allow-list or what a valid value is, and both repositories need the same definition.

**Impact:** The client and the server would each write their own list, and a key could be accepted on one side and refused on the other.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 1.1, Step 1: the thirteen keys with their direction and variable, what `Check` refuses and accepts, the limits of the two texts, the revision, the path.

### 2: Implement

`answer.go` and `keys.go` in the new package `mind-palace/session/reposettings`, with the signatures of the section's Interfaces.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [x] VERIFY: `cd mind-palace && go vet ./session/... && GOOS=windows go vet ./session/...`
- [x] `Keys` holds exactly the thirteen keys of the design, in its order, and no path, address or secret
- [x] `Check` refuses an unknown key, a value of the wrong type, a pattern that does not compile, more than 20 patterns and more than 50 paths

## Files

- `mind-palace/session/reposettings/answer.go`
- `mind-palace/session/reposettings/keys.go`
- `mind-palace/session/reposettings/answer_test.go`
- `mind-palace/session/reposettings/keys_test.go`

## Work Log

### 2027-01-01T17:19:12.601Z - Built in the worktree on branch feat/0072-phase-1 (commits 1fe80861, 8c9fcc3f, f8bfcc96, ba66c3ea): the package session/reposettings with the answer of the route, the allow-list of 13 keys, Check for one scope's input, Accept for what a client takes of an answer, and CheckText. Beyond the plan's first text, after the implementer's concerns, two security checks and the task review: a client keeps each list entry that is valid alone (no count limit on an answer's joined list); an excludePaths entry of a workspace or a project is a folder relative to the repository's top folder (no absolute path, no `**`); path entries that can match nothing are refused on input; a setting that does not decode never fails the whole answer; and the redactor no longer masks a match of no length. Task review (opus) and one fix round, re-review clean.
