---
id: 0293-ana
title: Store the neutral record beside each transcript line
purpose: Every new transcript line has the neutral record of design 0041-he5, and no output changes.
type: feat
status: complete
priority: "2"
created: "2026-12-23T14:28:08.750Z"
updated: "2026-12-23T15:59:45.209Z"
started: "2026-12-23T14:47:00.747Z"
completed: "2026-12-23T15:59:45.209Z"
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
    'Pull request #130': https://github.com/robbiebyrd/clued/pull/130
  plans:
    - ["0042-xa0", "included", ["1.1", "1.2"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Store the neutral record beside each transcript line

## Problem Statement

A stored line does not say which agent wrote it, and nothing keeps the neutral record that `agentline.Decode` makes. This is story C of design 0041-he5.

**Impact:** Without `agent` a Codex line would be read as Claude Code's, and without `cwd` on the line an excluded folder could not be honoured for Codex.

## Steps

### 1: Line fields

Section 1.1: `agent`, `cwd` and `agent_line` on both line types; written and removed as one unit on all three write methods and both stores; hidden from every whole-line read.

### 2: Decorator

Section 1.2: `linestore.Wrap` between the redactor and the event decorator; the server refuses another agent's line without `cwd`; the golden harness uses the decorator. Lines with notes are counted, and an unknown type is logged once, never its content.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/agentline/... ./session/memsession ./cli ./server/sessionapi`: every write carries the record, a panic still stores the line, an unknown type is stored, counted and logged once, a Codex line without a folder is answered 400
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./session/...`: both stores remove absent fields and hide the record, `session_full` included
- [x] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`: Claude Code output is unchanged on every reader
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:28:10.530Z - Ready (2026-12-23): the owner approved design 0041-he5, and 0290-spf and 0291-y6w are on main. Can run beside the first enricher story.

### 2026-12-23T15:56:11.536Z - 2026-12-23: PR #130 has main merged in. One CI failure came from a timing gap in the test of the hook event fill job, not from this change; the test is corrected in the same PR.

### 2026-12-23T15:59:39.318Z - Merged in PR #130 (2026-12-23). The full race suite and the goldens pass on the merged code, the MongoDB suites in CI; reviewed twice, every finding handled.
