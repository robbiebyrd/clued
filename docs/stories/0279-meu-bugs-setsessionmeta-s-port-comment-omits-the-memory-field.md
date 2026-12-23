---
id: 0279-meu
title: SetSessionMeta's port comment omits the memory field
purpose: The comment on the `SetSessionMeta` port lists every field the transport and the ingest set through it.
type: bugs
status: complete
priority: "5"
effort: XS
created: "2026-12-23T04:23:56.781Z"
updated: "2026-12-23T06:53:40.011Z"
started: "2026-12-23T06:50:47.851Z"
completed: "2026-12-23T06:53:40.011Z"
tags:
  - session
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

# SetSessionMeta's port comment omits the memory field

## Problem Statement

`mind-palace/session/store.go:448-450` lists eight fields `SetSessionMeta` carries, but the transport (`server/sessionapi/sessionapi.go:526`) and the ingest (`session/ingest/ingest.go:277`) also set `memory`, the `off` mark `CLUED_MEMORY=off` produces. Found by the verification of `PROTOCOL.md` section 7 (story 0271-i33); `PROTOCOL.md` 7.3's `/sessions/{id}/meta` row now names `memory`.

**Impact:** A store plugin author following the comment may not persist `memory`, and the memory engine then runs on a session the user marked off.

## Steps

### 1: Add memory to the comment

Name `memory` beside the eight fields, with what sets it and what reads it.

## Acceptance Criteria

- [x] [MANUAL] The `SetSessionMeta` comment names every field `sessionapi.go` and `ingest.go` pass to it, including `memory`

## Work Log

### 2026-12-23T06:50:48.661Z - Fixed (2026-12-23) on fix/doc-comments; the text was checked against the code it describes.

### 2026-12-23T06:53:39.447Z - Merged to main in PR #111.
