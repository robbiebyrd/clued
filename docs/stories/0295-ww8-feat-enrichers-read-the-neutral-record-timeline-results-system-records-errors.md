---
id: 0295-ww8
title: 'Enrichers read the neutral record: timeline, results, system records, errors'
purpose: The timeline, result details, turn times and error flags work for any agent.
type: feat
status: complete
priority: "2"
created: "2026-12-23T14:28:18.754Z"
updated: "2026-12-23T17:13:21.623Z"
started: "2026-12-23T15:56:09.345Z"
completed: "2026-12-23T17:13:21.623Z"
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
    'Pull request #133': https://github.com/robbiebyrd/clued/pull/133
  stories:
    - ["0294-a8a", "depends"]
  plans:
    - ["0042-xa0", "included", ["2.2"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Enrichers read the neutral record: timeline, results, system records, errors

## Problem Statement

`activity-kind`, `tool-result-detail`, `system-record` and `error-flag` decide what the timeline, the digest, the checks and the memory notes see. This is the second pull request of story D of design 0041-he5. It carries the rules that the Codex adapter's work log hands over.

**Impact:** A command that holds its call and result on one line, an exit code that comes on a later line, a failed turn or injected instructions would otherwise show wrong rows and false errors.

## Steps

### 1: Comparison and failing tests

Section 2.2: one-line actions, action updates, failed turns, injected steps and their author, declined calls, and `CheckedTexts` for error text.

### 2: Move

The four readers; the refusal texts stay only in the Claude Code adapter; the adapter's own reader tests get fixed expected values; the old readers removed in the last commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/enrichers ./session/agents/...`: the four readers on Claude Code and Codex lines
- [x] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`: Claude Code output is unchanged on every reader
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:28:19.866Z - Blocked (2026-12-23): waits only on the first enricher story, whose helper it uses.

### 2026-12-23T15:42:11.851Z - Started 2026-12-23 on top of the branch of 0294-a8a, which is in PR #131.

### 2026-12-23T16:44:40.250Z - 2026-12-23: built and reviewed twice; every important finding is corrected and confirmed (time per line on huge lines, a Codex prompt behind a picture, line counts of Codex commands). Left before the pull request: PROTOCOL.md 6.1.4 and 6.1.5, and a prompt behind a picture that could not be read.

### 2026-12-23T17:07:53.614Z - 2026-12-23: in PR #133; the last corrections were checked independently and found ready.

### 2026-12-23T17:13:17.795Z - Merged in PR #133 (2026-12-23). The full race suite and the goldens pass on the merged code, the MongoDB suites in CI.
