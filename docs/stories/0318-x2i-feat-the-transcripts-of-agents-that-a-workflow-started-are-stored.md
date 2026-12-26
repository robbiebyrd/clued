---
id: 0318-x2i
title: The transcripts of agents that a workflow started are stored
purpose: Claude Code keeps them in a folder of their own, which clued does not read.
type: feat
status: ready
priority: "3"
created: "2026-12-26T16:02:54.945Z"
updated: "2026-12-26T16:02:57.685Z"
tags:
  - capture
  - subagents
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test -race ./session/tail ./session/catchup ./session/daemon ./session/backfill`: the lines of a workflow agent are stored once, in local and remote mode and by a backfill
- [ ] VERIFY: `cd mind-palace && go test -race ./session/restore ./session/export`: they come back to the same place
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log
