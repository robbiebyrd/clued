---
id: 0318-x2i
title: The transcripts of agents that a workflow started are stored
purpose: Claude Code keeps them in a folder of their own, which clued does not read.
type: feat
status: complete
priority: "3"
created: "2026-12-26T16:02:54.945Z"
updated: "2026-12-26T17:15:24.746Z"
started: "2026-12-26T16:42:08.306Z"
completed: "2026-12-26T17:15:24.746Z"
tags:
  - capture
  - subagents
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 187: https://github.com/robbiebyrd/clued/pull/187
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# The transcripts of agents that a workflow started are stored

## Problem Statement

Claude Code writes the transcript of a subagent to `<session>/subagents/agent-<id>.jsonl`, and that of an agent that a workflow started to `<session>/subagents/workflows/<run>/agent-<id>.jsonl`. `tail.MirrorArtifacts` reads only the first folder. In a session of six days 197 of 260 agent files, with 29,825 of 42,221 lines, were of the second kind and are not stored.

**Impact:** What such agents did is missing from the session: it cannot be searched, exported or restored.

## Steps

### 1: Find out

How the ids are formed, whether one can come twice, and what restore, export and forget must do with the folder of the run.

### 2: Daemon, catch-up and backfill

Read the folders of workflows too, under the same rules as other subagent files. Name them so that they are restored to the same place.

### 3: Documents

PROTOCOL.md and docs/session-capture.md, with a word on the space that it takes.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/restore ./session/export`: they come back to the same place
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [x] VERIFY: `cd mind-palace && go test -race ./session/tail ./session/catchup ./session/daemon`: the lines of a workflow agent are stored once, in local and remote mode

## Work Log

### 2026-12-26T16:42:09.039Z - 2026-12-26: started, on a branch that builds on that of 0317-3jh. The user agreed to the space that it takes.

### 2026-12-26T16:57:06.274Z - 2026-12-26: written, and read by a second pair of eyes. The id is <run>.agent-<id>, which released servers take. The first criterion no longer names a backfill: that loads no subagents of Claude Code of any kind. Search reads only the main transcript, for every subagent, so these agents can be read, exported and restored, but not searched.

### 2026-12-26T17:15:22.924Z - 2026-12-26: merged (PR 187). The whole race suite with MongoDB passed (123 packages).
