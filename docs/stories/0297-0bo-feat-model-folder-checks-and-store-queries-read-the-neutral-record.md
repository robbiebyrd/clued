---
id: 0297-0bo
title: Model, folder checks and store queries read the neutral record
purpose: The session's model, excluded folders and the store's own queries work for any agent.
type: feat
status: blocked
priority: "2"
created: "2026-12-23T14:28:26.148Z"
updated: "2026-12-23T14:45:20.631Z"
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
  stories:
    - ["0293-ana", "depends"]
  plans:
    - ["0042-xa0", "included", ["4.1"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
---

# Model, folder checks and store queries read the neutral record

## Problem Statement

Model tracking, the session fields, the excluded-folder check and three store queries read raw Claude Code paths. This is story F of design 0041-he5.

**Impact:** `excludePaths` must stop a Codex line by the folder sent with it before Codex capture is switched on.

## Steps

### 1: Failing tests

Section 4.1: a model from a `turn_context` line, an excluded folder without a hook event and over two store instances, `sessiontest` with half of the lines lacking a record.

### 2: Move

`modeltrack`, `sidecar`, `redact/store.go`, and `LastModelBefore`, `Activities` and `ErrorCounts` in both stores. `ErrorCounts` takes a failed Codex action once, by the id that story 0295-ww8 stores.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/modeltrack ./session/sidecar ./session/redact ./session/memsession`: an excluded folder stores nothing on any write method, and the last model is found with and without records
- [ ] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`: the same queries on MongoDB
- [ ] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`: Claude Code output is unchanged on every reader
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:28:27.277Z - Blocked (2026-12-23): waits only on the story that stores the record. Can run beside the second enricher story.
