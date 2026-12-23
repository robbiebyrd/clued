---
id: 0272-omt
title: manifest_test.go comment names the renamed docs/agents.md
purpose: A comment in the manifest test points at a page that no longer exists.
type: bugs
status: complete
priority: "5"
effort: XS
created: "2026-12-23T04:22:45.485Z"
updated: "2026-12-23T06:50:26.759Z"
started: "2026-12-23T06:50:24.222Z"
completed: "2026-12-23T06:50:26.759Z"
tags:
  - docs
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
progress:
  "1":
    status: complete
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# manifest_test.go comment names the renamed docs/agents.md

## Problem Statement

`mind-palace/plugin/manifest_test.go:119` has a comment that names `docs/agents.md`; plan 0040-q5c renamed that page to `docs/other-agents.md`. Found by the verification pass of story 0271-i33, which changes no Go code outside `docs_test.go`.

**Impact:** A reader of the test follows the comment to a missing file. Nothing else.

## Steps

### 1: Update the comment

Change `docs/agents.md` to `docs/other-agents.md` in the comment at `mind-palace/plugin/manifest_test.go:119`.

## Acceptance Criteria

- [x] VERIFY: ! grep -q 'docs/agents.md' mind-palace/plugin/manifest_test.go

## Work Log

### 2026-12-23T06:50:26.084Z - Already fixed on main (2026-12-23): PR #104 rewrote the comment; the verify command passes.
