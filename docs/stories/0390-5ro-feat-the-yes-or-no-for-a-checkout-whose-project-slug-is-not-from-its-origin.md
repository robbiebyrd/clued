---
id: 0390-5ro
title: The yes or no for a checkout whose project slug is not from its origin
purpose: A committed `remote.project` can not put a checkout under a workspace's settings without the machine's user saying yes.
type: feat
status: complete
priority: "3"
effort: S
created: "2027-01-01T04:50:43.661Z"
updated: "2027-01-01T18:19:20.871Z"
started: "2027-01-01T18:10:37.156Z"
completed: "2027-01-01T18:19:20.871Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 4
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/reposettings/allowed.go
      - mind-palace/session/reposettings/allowed_test.go
  stories:
    - ["0389-xoz", "depends"]
  plans:
    - ["0072-bp4", "included", ["2.2"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The yes or no for a checkout whose project slug is not from its origin

## Problem Statement

A slug that comes from `remote.project` or from the directory's name is chosen by a file or a folder name, not by the repository's origin. The design lets the cloud's values apply there only after the user allowed that checkout, and the answer is kept by server, account, folder, slug and authority.

**Impact:** A fork or an unrelated checkout could be opted into a workspace's authority, loosened capture included.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 2.2, Step 1.

### 2: Implement

`allowed.go`: `Root`, `Decision`, `Store.Decided` and `Store.Decide`, with `repositories-allowed.json` written under the store's lock.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [x] A decision holds only for its five parts; when one of them changes the checkout is undecided again
- [x] The same decision is found from a subfolder and through a symlink

## Files

- `mind-palace/session/reposettings/allowed.go`
- `mind-palace/session/reposettings/allowed_test.go`

## Work Log

### 2027-01-01T18:19:14.046Z - Built in the worktree on branch feat/0072-phase-2 (commit 0964928d): session/reposettings/allowed.go with Root (the checkout's top folder, symlinks resolved), Decision, Decided and Decide. A yes or a no is kept in repositories-allowed.json, mode 0600, written under the store's lock, and holds only for its five parts: server, account, top folder, slug and authority. Task review (opus): approved, no Critical or Important finding; five minor points are decided and go to the phase's fix wave (an entry with missing parts never counts, a damaged entry does not cost the others, Decide checks that the machine is still linked, any no wins, two more tests).
