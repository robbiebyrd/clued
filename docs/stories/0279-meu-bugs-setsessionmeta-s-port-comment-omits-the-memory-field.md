---
id: 0279-meu
title: SetSessionMeta's port comment omits the memory field
purpose: The comment on the `SetSessionMeta` port lists every field the transport and the ingest set through it.
type: bugs
status: pending
priority: "5"
effort: XS
created: "2026-12-23T04:23:56.781Z"
updated: "2026-12-23T04:23:56.781Z"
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
progress:
  "1":
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# SetSessionMeta's port comment omits the memory field

## Problem Statement

`mind-palace/session/store.go:448-450` lists eight fields `SetSessionMeta` carries, but the transport (`server/sessionapi/sessionapi.go:526`) and the ingest (`session/ingest/ingest.go:277`) also set `memory`, the `off` mark `CLUED_MEMORY=off` produces. Found by the verification of `PROTOCOL.md` section 7 (story 0271-i33); `PROTOCOL.md` 7.3's `/sessions/{id}/meta` row now names `memory`.

**Impact:** A store plugin author following the comment may not persist `memory`, and the memory engine then runs on a session the user marked off.

## Steps

### 1: Add memory to the comment

Name `memory` beside the eight fields, with what sets it and what reads it.

## Acceptance Criteria

- [ ] [MANUAL] The `SetSessionMeta` comment names every field `sessionapi.go` and `ingest.go` pass to it, including `memory`

## Work Log
