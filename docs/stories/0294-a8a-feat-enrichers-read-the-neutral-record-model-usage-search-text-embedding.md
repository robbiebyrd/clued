---
id: 0294-a8a
title: 'Enrichers read the neutral record: model, usage, search text, embedding'
purpose: Four enrichers work for any agent, and the eight unused ones leave other agents' lines alone.
type: feat
status: in_progress
priority: "2"
created: "2026-12-23T14:28:14.403Z"
updated: "2026-12-23T14:47:02.626Z"
started: "2026-12-23T14:47:01.914Z"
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
  plans:
    - ["0042-xa0", "included", ["2.1"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: in_progress
  "2":
    status: pending
---

# Enrichers read the neutral record: model, usage, search text, embedding

## Problem Statement

The enrichers parse Claude Code's line shape. This is the first pull request of story D of design 0041-he5: the helper that decodes a stored line, the four readers that need only a field or two, and the guard on the eight enrichers whose results nobody uses.

**Impact:** An enricher marks a line it does not know as skipped for good, so the readers must be ready before the first Codex line is stored.

## Steps

### 1: Comparison and failing tests

Section 2.1: old and new reader on every 0290 line; usage per request with cached tokens subtracted; another thread's usage skipped; the first 1,024 characters of injected text in search.

### 2: Move and guard

`agentline.OfDoc` and `agentline.LineText`; the four readers; the guard; the old readers removed in the last commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/enrichers ./session/agentline/...`: the four readers on Claude Code and Codex lines, and the guard on all eight
- [ ] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`: Claude Code output is unchanged on every reader
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:28:16.197Z - Ready (2026-12-23): needs only the adapters, which are on main (0291-y6w, 0217-mo2). Can run beside the story that stores the record; they share no file.
