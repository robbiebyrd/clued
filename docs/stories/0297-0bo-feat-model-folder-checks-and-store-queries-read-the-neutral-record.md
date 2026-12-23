---
id: 0297-0bo
title: Model, folder checks and store queries read the neutral record
purpose: The session's model, excluded folders and the store's own queries work for any agent.
type: feat
status: complete
priority: "2"
created: "2026-12-23T14:28:26.148Z"
updated: "2026-12-23T17:13:28.630Z"
started: "2026-12-23T15:59:51.003Z"
completed: "2026-12-23T17:13:28.630Z"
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
    'Pull request #134': https://github.com/robbiebyrd/clued/pull/134
  stories:
    - ["0293-ana", "depends"]
  plans:
    - ["0042-xa0", "included", ["4.1"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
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

- [x] VERIFY: `cd mind-palace && go test -race ./session/modeltrack ./session/sidecar ./session/redact ./session/memsession`: an excluded folder stores nothing on any write method, and the last model is found with and without records
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`: the same queries on MongoDB
- [x] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`: Claude Code output is unchanged on every reader
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:28:27.277Z - Blocked (2026-12-23): waits only on the story that stores the record. Can run beside the second enricher story.

### 2026-12-23T15:42:12.945Z - Started 2026-12-23 on top of the branch of 0293-ana, which is in PR #130. The excluded-folder check is also tested through the server's routes.

### 2026-12-23T16:44:40.542Z - 2026-12-23: built and reviewed twice, no important finding. Left before the pull request: one shared decoder for file addresses in the folder check, and two sentences of PROTOCOL.md.

### 2026-12-23T16:50:45.661Z - For design 0031-qi8 (Codex on native Windows), when it is built: excludePaths must also read a command's folder written as a plain Windows path (drive or share), and strip the prefixes of verbatim and device paths before it compares. On macOS and Linux both cannot occur; a command's whole path is checked there through the record.

### 2026-12-23T17:07:53.995Z - 2026-12-23: in PR #134, on top of PR #133; the last corrections were checked independently and found ready.

### 2026-12-23T17:13:23.148Z - Merged in PR #134 (2026-12-23). The full race suite and the goldens pass on the merged code, the MongoDB suites in CI.
