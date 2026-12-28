---
id: 0357-939
title: A session's git branch is stored without masking, and a ticket key in it shows as a link
purpose: What a masking rule hides in a prompt or a command is hidden in the session's branch name too.
type: bugs
status: pending
priority: "3"
effort: S
created: "2026-12-28T17:18:42.657Z"
updated: "2026-12-28T17:18:42.657Z"
tags:
  - capture
  - privacy
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/redact/store.go
      - mind-palace/session/links/links.go
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
---

# A session's git branch is stored without masking, and a ticket key in it shows as a link

## Problem Statement

With `redactAtCapture` on, the store wrapper masks what is written of a session, but `SetGitInfoIfMissing` stores `git_branch` as it is. A branch named after a ticket whose key a user pattern masks (for example `feature/HID-12-rename`) is stored in clear, and when a session's links are read, a ticket key in the branch is shown as a link. Found by reading the code while 0355-awl was built, on 2026-12-28; not reproduced with a test yet.

**Impact:** A ticket key or a name that a rule masks everywhere else in a session can be read from the session's branch and from its links.

## Steps

### 1: Reproduce

A failing test through the store wrapper: a branch that a user pattern matches, and the links read of that session.

### 2: Decide

Mask the branch as any other text (then `find_sessions` by branch no longer finds it), or keep the branch and leave out the link made from it. Robbie's decision.

### 3: Build

In `session/redact` and where links are read from the branch.

### 4: Guide and protocol

What masking does with a branch name.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/...`
- [ ] VERIFY: A test shows what is stored of a branch name that a masking rule matches, and that no link shows what the rule hides

## Files

- `mind-palace/session/redact/store.go`
- `mind-palace/session/links/links.go`

## Work Log
