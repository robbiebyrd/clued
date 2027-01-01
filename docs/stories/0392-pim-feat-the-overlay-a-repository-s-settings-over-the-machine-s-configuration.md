---
id: 0392-pim
title: 'The overlay: a repository''s settings over the machine''s configuration'
purpose: The cloud's values apply in the design's order, and one that loosens only after this machine announced it.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:50:46.841Z"
updated: "2027-01-01T19:28:53.663Z"
started: "2027-01-01T19:18:04.016Z"
completed: "2027-01-01T19:28:53.663Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 6
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/reposettings/apply.go
      - mind-palace/session/reposettings/apply_test.go
  stories:
    - ["0388-j0m", "depends"]
    - ["0389-xoz", "depends"]
  plans:
    - ["0072-bp4", "included", ["3.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The overlay: a repository's settings over the machine's configuration

## Problem Statement

The copy is stored and nothing applies it. The rules of the design meet here: the order of the layers, the joined lists, what loosens, what is held back until it is announced, and what stops 24 hours after the server's last answer.

**Impact:** This is where a machine's redaction, content capture, link capture and code sync could be loosened unseen.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 3.1, Step 1.

### 2: Implement

`apply.go`: `Change`, `Use`, `Applied`, `Effective`, `Loosening` and `Unannounced`, by the rules of the section's Step 3.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [x] A loosening value of each of the five keys with a direction keeps the machine's value until a mark names its key, value and source
- [x] A value announced in a session start applies from that session's next call
- [x] After 24 hours, and with a clock set back, only tightening values and the entries of the joined lists apply
- [x] A key that an environment variable sets is no change
- [x] A copy of another identity and a checkout without a yes apply nothing

## Files

- `mind-palace/session/reposettings/apply.go`
- `mind-palace/session/reposettings/apply_test.go`

## Work Log

### 2027-01-01T19:28:45.468Z - Built in the worktree on branch feat/0072-phase-3 (commit 61b7a071 after the rebase onto main): session/reposettings/apply.go with Effective, Use, Change, Applied, Loosening and Unannounced. A copy's settings are laid over the machine's own configuration; a value that loosens waits for its mark, a loosening value of the policy is dropped, after 24 hours only tightening values and the lists stay, and another account's copy or a checkout without a yes applies nothing. An excludePaths entry of a workspace or a project is resolved against the repository's top folder, and what the matcher drops is reported in Change.Skipped. Task review (opus): spec compliant, approved, no Critical or Important finding; five minor points are decided and go to the phase's fix wave (what an announced captureContent brings with it, an entry that can never match, an entry the machine already has, a test over all keys, a loader warning printed three times).
