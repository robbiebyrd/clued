---
id: 0296-3qi
title: Queries, pages and memory notes read the neutral record
purpose: Errors, checks, budget, export pages, event excerpts, memory notes and the digest work for any agent.
type: feat
status: complete
priority: "2"
created: "2026-12-23T14:28:23.322Z"
updated: "2026-12-23T19:39:55.289Z"
started: "2026-12-23T17:13:39.833Z"
completed: "2026-12-23T19:39:55.289Z"
tags:
  - agents
  - transcripts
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
    PR 144: https://github.com/robbiebyrd/clued/pull/144
  stories:
    - ["0295-ww8", "depends"]
    - ["0293-ana", "depends"]
  plans:
    - ["0042-xa0", "included", ["3.1", "3.2"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Queries, pages and memory notes read the neutral record

## Problem Statement

Five readers and the memory extractor still parse Claude Code's lines or expect a call and its result on two lines. This is story E of design 0041-he5. It also joins a subagent's answer to its spawn call by the author of the message, which the digest needs for Codex.

**Impact:** A Codex check would have no exit code, an unfinished command could count as passed, and the digest would not show what a subagent returned.

## Steps

### 1: Queries

Section 3.1: `FindErrors`, `Verification`, the budget's newest request, a call that keeps its own detail, turn statistics with failed turns, which are read only for sessions of other agents.

### 2: Output

Section 3.2: `render.Build`, event excerpts, the memory extractor and the digest, which reads the messages between agents with a second query and only for sessions of other agents; `session.LineText` and `session.ResultText` removed.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/query ./session/render ./session/sessionevents ./session/summary ./session/digest`: the readers on Claude Code and Codex lines; a Claude Code session of more than 500 rows keeps its digest and turn statistics
- [x] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`: Claude Code output is unchanged on every reader
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:28:24.403Z - Blocked (2026-12-23): waits only on the second enricher story, because these readers use what it stores.

### 2026-12-23T14:45:26.751Z - Also waits on 0293-ana (2026-12-23): it adds the field agent to a line and to the result of ErrorLines, which these readers need to compile and to pick the adapter.

### 2026-12-23T15:59:53.475Z - 2026-12-23: 0293-ana is merged; waits only on 0295-ww8, which is being built.

### 2026-12-23T17:13:41.551Z - Unblocked and started 2026-12-23: 0293-ana (PR #130) and 0295-ww8 (PR #133) are merged.

### 2026-12-23T19:39:53.292Z - Merged in PR 144. Queries, pages, excerpts, notes and digests read the neutral record; Claude Code output is unchanged. Known limit: when two identical Codex commands run at once and the older one ends last with a failure, the note lists it until the command succeeds again.
