---
id: 0275-5jj
title: Plan schema's "File URL" spec alternative is the scp pattern, so https specs without an extension fail plans but pass stories
purpose: A spec link that one schema accepts, the other accepts too.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-23T04:23:13.618Z"
updated: "2026-12-23T07:26:56.478Z"
started: "2026-12-23T06:53:07.021Z"
completed: "2026-12-23T07:26:56.478Z"
tags:
  - schema
  - plans
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/116
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Plan schema's "File URL" spec alternative is the scp pattern, so https specs without an extension fail plans but pass stories

## Problem Statement

In `mind-palace/schema/plan.schema.json:160`, the second alternative of `links.specs`, labelled "File URL", is the scp-style `user@host:path` pattern rather than an `https?://` URL pattern. `story.schema.json:173` has `^https?://` there. So an `https://` spec without a file extension (a wiki page, a Google Doc) passes the story schema and fails the plan schema, and `plan_addSpec` refuses what `story_addSpec` accepts. Found by the verification of `PROTOCOL.md` sections 10 and 11 (story 0271-i33).

**Impact:** A design kept at a URL without an extension cannot be linked from a plan, only from a story; the error names a pattern that does not match the label.

## Steps

### 1: Reproduce

A test in `schema/` or `service/` that validates a plan whose `links.specs` holds `https://example.test/design` fails today.

### 2: Align the pattern

Give the plan schema's "File URL" alternative the same `^https?://` pattern as the story schema (and keep an scp alternative if one is wanted, under its own label); update `PROTOCOL.md` section 10's spec link description.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go test ./schema/... ./service/...
- [x] [MANUAL] A plan and a story with `links.specs: ["https://example.test/design"]` both validate

## Work Log

### 2026-12-23T07:21:44.277Z - Implemented, reviewed and the findings fixed; PR #116 open.

### 2026-12-23T07:26:54.905Z - Merged to main in PR #116.
