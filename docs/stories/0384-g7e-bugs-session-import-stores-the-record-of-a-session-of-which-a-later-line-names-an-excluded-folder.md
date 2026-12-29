---
id: 0384-g7e
title: session import stores the record of a session of which a later line names an excluded folder
purpose: An import stores nothing of a session that was in a folder under excludePaths, and counts what it stored rightly.
type: bugs
status: complete
priority: "4"
effort: S
created: "2026-12-29T05:38:10.606Z"
updated: "2026-12-29T15:36:00.121Z"
started: "2026-12-29T14:47:19.038Z"
completed: "2026-12-29T15:36:00.121Z"
tags:
  - privacy
  - import
  - excludePaths
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/session.go
      - mind-palace/session/backfill/excluded.go
      - mind-palace/session/exclusion/exclusion.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# session import stores the record of a session of which a later line names an excluded folder

## Problem Statement

`session import` stores the record of a session before its lines are judged. When the first line names an excluded folder nothing is stored; when only a later line does, the record is stored, the lines are dropped by the store, and they are counted as imported all the same (2 reported, 0 stored). It does not ask the marker that the hooks keep in remote mode (0379-yer). Found and tried with JSONL files by the agent on 0379-yer on 2026-12-29. `session backfill` had the same fault and was corrected there (`b0e2efbe`): it judges a session by its transcripts, those of its subagents and the marker before it stores the record.

**Impact:** The record of an excluded session (its folder, times and git info) gets into the store, or to the server, when someone imports it by hand. Its lines do not. The count misleads.

## Steps

### 1: Reproduce

A failing test: an import whose second line names an excluded folder, and one of a session that only the marker knows.

### 2: Build

Judge the whole of what is imported before the record is stored, by the rule that backfill uses since 0379-yer and without a second copy of it. An excluded session is left out whole and reported as such. Say what an import does with subagent lines and with the formats other than JSONL.

### 3: Docs

PROTOCOL.md, the command's help and the capture guide in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./cli`
- [x] VERIFY: An import of a session of which any line, or the marker, names an excluded folder stores nothing and reports no line as imported

## Files

- `mind-palace/cli/session.go`

## Work Log

### 2026-12-29T05:38:12.761Z - Filed on 2026-12-29 on Robbie's word (file the gap). Not started. It builds on the backfill change of 0379-yer, which has not merged yet.

### 2026-12-29T14:25:38.098Z - Also in this story, decided by Robbie on 2026-12-29: since 0381 an import judges the folders of the session by following symlinks on this machine, though a session from another machine names folders of that one. With excludePaths set on Windows, an imported session that names a network folder (two backslashes, server, share) could make Windows contact that server. Not tried on Windows. An import of a session from another machine should go by names only.

### 2026-12-29T14:47:21.774Z - Started on 2026-12-29 at Robbie's word, with an Opus agent at medium effort, on main at v1.2.118. Decided by the lead: a zip that names another host goes by the names of its folders only; one of this host, or a file that names none (a JSONL does not), follows symlinks as capture does, so that no exclusion gets weaker; an import never asks the file system for a network path, since a file can name any host. A session left out is counted in left_out, as in session backfill.

### 2026-12-29T15:19:15.073Z - Built by the agent as cd255191, rebased as 15ce4123, reviewed by the lead, pull request 245. The rule of session backfill is shared as exclusion.Judge. A zip holds the host of a session that hooks captured; the first part of the name is compared, without case. The race suite, the plugin tests and the MongoDB suite passed; the lead tried the built binary on a real MongoDB with sessions excluded by a later line, by a symlink and in a JSONL. Nothing ran on Windows. Open and in the pull request: an import does not keep a session's host, automounts are no network paths, a server with excludePaths of its own judges part by part.

### 2026-12-29T15:35:57.826Z - Merged as pull request 245 with 19 checks passed and no alerts, released in v1.2.119.
