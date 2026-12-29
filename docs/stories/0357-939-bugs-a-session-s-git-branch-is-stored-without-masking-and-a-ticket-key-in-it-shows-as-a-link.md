---
id: 0357-939
title: A session's git branch is stored without masking, and a ticket key in it shows as a link
purpose: What a masking rule hides in a prompt or a command is hidden in the session's branch name too.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-28T17:18:42.657Z"
updated: "2026-12-28T18:38:54.621Z"
started: "2026-12-28T18:01:23.305Z"
completed: "2026-12-28T18:21:10.870Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test shows what is stored of a branch name that a masking rule matches, and that no link shows what the rule hides

## Files

- `mind-palace/session/redact/store.go`
- `mind-palace/session/links/links.go`

## Work Log

### 2026-12-28T18:01:26.256Z - Step 2, decided by Robbie on 2026-12-28 in the question dialog: keep the branch, drop its link. The branch stays stored in clear and searchable; the link made from it is left out when a masking rule hides its key. An Opus agent builds it on branch fix/0357-branch-link.

### 2026-12-28T18:15:15.420Z - Built by an Opus agent and reviewed by the lead; commit ebd94649, pull request 218. links.Of is the one place that makes a link from the branch; it takes the redactor of the store that is read and makes the link by the rule of 0355-awl, with the whole branch name as the text for the rules. Every reader in session/query passes the store's redactor (the session's links, find_sessions, the session context, the full session, the work links). The prime report and the context templates opened the store without its masking and now read through it. For the pattern HID-\d+ and the branch feature/HID-12-rename: with masking on the branch is stored as it is and there is no link; with masking off the link HID-12 is there as before. Links from a branch were never written into a session's stored links, so nothing is migrated. Left for Clued Cloud, read and not run: its store that picks masking per account has no way for redact.Of to find the rules, so a branch's link read there still shows a hidden key, and a call of links.Of in its tests needs the new argument once its module is raised.

### 2026-12-28T18:21:08.682Z - Merged on 2026-12-28 as 00a060b3, pull request 218, after all 19 checks passed. Criteria: go test -race ./session/... passed on the agent's machine and in CI; the tests in session/query/links_test.go, cli/session_links_test.go and cli/server_links_test.go show that the branch is stored as it is and that no link shows a key that a rule hides. What is left for Clued Cloud's readers is 0363-a7f.

### 2026-12-28T18:38:54.621Z - Released in clued v1.2.94 on 2026-12-28.
