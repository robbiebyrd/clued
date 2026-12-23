---
id: 0272-omt
title: manifest_test.go comment names the renamed docs/agents.md
purpose: A comment in the manifest test points at a page that no longer exists.
type: bugs
status: pending
priority: "5"
effort: XS
created: "2026-12-23T04:22:45.485Z"
updated: "2026-12-23T04:22:45.485Z"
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
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# manifest_test.go comment names the renamed docs/agents.md

## Problem Statement

`mind-palace/plugin/manifest_test.go:119` has a comment that names `docs/agents.md`; plan 0040-q5c renamed that page to `docs/other-agents.md`. Found by the verification pass of story 0271-i33, which changes no Go code outside `docs_test.go`.

**Impact:** A reader of the test follows the comment to a missing file. Nothing else.

## Steps

### 1: Update the comment

Change `docs/agents.md` to `docs/other-agents.md` in the comment at `mind-palace/plugin/manifest_test.go:119`.

## Acceptance Criteria

- [ ] VERIFY: ! grep -q 'docs/agents.md' mind-palace/plugin/manifest_test.go

## Work Log
