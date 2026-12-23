---
id: 0278-wsl
title: Subset's doc comment names two dropped tools; localTools drops seven
purpose: The comment on `sessionmcp.Subset` lists the tools remote mode leaves out.
type: bugs
status: complete
priority: "5"
effort: XS
created: "2026-12-23T04:23:52.091Z"
updated: "2026-12-23T06:53:37.782Z"
started: "2026-12-23T06:50:43.568Z"
completed: "2026-12-23T06:53:37.782Z"
tags:
  - mcp
  - remote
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
    pull-request: https://github.com/robbiebyrd/clued/pull/111
progress:
  "1":
    status: complete
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Subset's doc comment names two dropped tools; localTools drops seven

## Problem Statement

`mind-palace/session/sessionmcp/sessionmcp.go:120-122` says `Subset(true)` leaves out `restore_session` and `prime_context`, while `localTools` (line 60) holds seven names: `restore_session`, `prime_context`, `forget_session`, `forget_memory`, `export_session`, `render_context`, `list_context_templates`. Found by the verification of `PROTOCOL.md` sections 7 and 8 (story 0271-i33); `PROTOCOL.md` 7.7 now lists the seven.

**Impact:** A reader of the comment believes five tools are served remotely that are not.

## Steps

### 1: Point the comment at localTools

Say that remote mode leaves out every tool in `localTools` and why (they need the local daemon, store or config), instead of naming two.

## Acceptance Criteria

- [x] [MANUAL] The `Subset` doc comment agrees with the contents of `localTools`

## Work Log

### 2026-12-23T06:50:45.125Z - Fixed (2026-12-23) on fix/doc-comments; the text was checked against the code it describes.

### 2026-12-23T06:53:36.835Z - Merged to main in PR #111.
