---
id: 0389-xoz
title: 'The client''s copy of a repository''s settings: file, lock and fetch numbers'
purpose: A client keeps the server's last answer for a repository safely, whatever order its fetches end in.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:50:41.850Z"
updated: "2027-01-01T04:50:41.850Z"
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
    status: pending
  "2":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [ ] An outcome of an earlier fetch, a fetch that ends after a logout and a fetch of another login write nothing
- [ ] A mark stays only while the answer holds its key, value and source, and goes when the copy is cleared
- [ ] A slug that is no safe file name writes no file
- [ ] The copy is a file of mode 0600 in a folder of mode 0700 and holds a fingerprint of the credential, never the credential

## Files

- `mind-palace/session/reposettings/copy.go`
- `mind-palace/session/reposettings/copy_test.go`

## Work Log
