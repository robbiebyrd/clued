---
id: 0387-ouo
title: 'Repository settings: the answer, the allow-list and the check of a value'
purpose: Clued and Clued Cloud share one definition of what a workspace and a project may set for a repository.
type: feat
status: pending
priority: "3"
effort: S
created: "2027-01-01T04:50:32.215Z"
updated: "2027-01-01T04:50:32.215Z"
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
    status: pending
  "2":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [ ] VERIFY: `cd mind-palace && go vet ./session/... && GOOS=windows go vet ./session/...`
- [ ] `Keys` holds exactly the thirteen keys of the design, in its order, and no path, address or secret
- [ ] `Check` refuses an unknown key, a value of the wrong type, a pattern that does not compile, more than 20 patterns and more than 50 paths

## Files

- `mind-palace/session/reposettings/answer.go`
- `mind-palace/session/reposettings/keys.go`
- `mind-palace/session/reposettings/answer_test.go`
- `mind-palace/session/reposettings/keys_test.go`

## Work Log
