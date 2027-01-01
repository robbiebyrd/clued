---
id: 0389-xoz
title: 'The client''s copy of a repository''s settings: file, lock and fetch numbers'
purpose: A client keeps the server's last answer for a repository safely, whatever order its fetches end in.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:50:41.850Z"
updated: "2027-01-01T18:10:33.710Z"
started: "2027-01-01T18:02:06.128Z"
completed: "2027-01-01T18:10:33.710Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 3
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/reposettings/copy.go
      - mind-palace/session/reposettings/copy_test.go
  stories:
    - ["0387-ouo", "depends"]
  plans:
    - ["0072-bp4", "included", ["2.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The client's copy of a repository's settings: file, lock and fetch numbers

## Problem Statement

The client has no place to keep what Clued Cloud answered for a repository. Several clued processes fetch at once, so an older answer could replace a newer one, or bring back a copy that a 401 or a logout removed.

**Impact:** A removed member's machine could keep applying a workspace's values, and a value could apply without its notice.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 2.1, Step 1.

### 2: Implement

`copy.go`: `Identity`, `Mark`, `Copy`, `Outcome` and `Store` with `Read`, `Begin`, `Commit`, `Announce` and `Logout`, by the rules of the section's Step 3.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [x] An outcome of an earlier fetch, a fetch that ends after a logout and a fetch of another login write nothing
- [x] A mark stays only while the answer holds its key, value and source, and goes when the copy is cleared
- [x] A slug that is no safe file name writes no file
- [x] The copy is a file of mode 0600 in a folder of mode 0700 and holds a fingerprint of the credential, never the credential

## Files

- `mind-palace/session/reposettings/copy.go`
- `mind-palace/session/reposettings/copy_test.go`

## Work Log

### 2027-01-01T18:10:24.262Z - Built in the worktree on branch feat/0072-phase-2 (commit e16a2d58): session/reposettings/copy.go with Identity and IdentityOf, Mark, Copy, Outcome and the Store (Path, Read, Begin, Commit, Announce, Logout). The number, the identity, the lock and the slug are all checked before any write. Differences from the first text: the fingerprint follows the credential in use (the token, and the server key only without a token); Answer.GuidanceRevision was added so that a guidance mark says what the copy still holds; a lost fetch number goes on after the highest number of the copies. Task review (opus): approved, no Critical or Important finding; two minor points (the server address in an identity, marks and a change of authority) are decided and go to the phase's fix wave.
