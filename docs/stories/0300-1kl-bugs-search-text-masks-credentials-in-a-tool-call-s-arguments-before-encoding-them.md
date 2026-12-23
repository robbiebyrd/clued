---
id: 0300-1kl
title: Search text masks credentials in a tool call's arguments before encoding them
purpose: A credential in a call's arguments is masked in the search index wherever it stands
type: bugs
status: complete
priority: "2"
created: "2026-12-23T15:56:50.544Z"
updated: "2026-12-23T17:19:55.717Z"
started: "2026-12-23T15:56:53.188Z"
completed: "2026-12-23T17:19:55.717Z"
tags:
  - privacy
  - search
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    Pull request: https://github.com/robbiebyrd/clued/pull/136
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Search text masks credentials in a tool call's arguments before encoding them

## Problem Statement

The `search-text` enricher masks credentials after a call's arguments are encoded as JSON. Encoding writes a line break as `\n` and `<` as `\u003c`, so a pattern that needs a word boundary does not recognise a credential that follows directly.

**Impact:** Such a credential stays readable in the search index. The stored line holds it too unless `redactAtCapture` is on, and with that setting it is masked before it reaches the index.

## Steps

### 1: Failing tests

A credential after a line break, a tab, `<`, `>`, `&` and a quote in an argument, in nested objects, lists and keys, on Claude Code and Codex lines, also where the text is cut.

### 2: Mask before encoding

Mask the strings of the arguments before they become JSON. The text of a call without a credential does not change.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/enrichers ./session/agentline/...`: a credential is masked wherever it stands in an argument, and other text is unchanged
- [x] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata`: Claude Code output is unchanged
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-23T17:15:13.225Z - 2026-12-23: in https://github.com/robbiebyrd/clued/pull/136. The review widened it: results, scripts and damaged JSON are covered too, because the patterns themselves accept a credential after an escape. The same gap in session/redact is story 0301-y5e.

### 2026-12-23T17:19:51.176Z - Merged in PR #136 (2026-12-23). The full race suite and the goldens pass, also on MongoDB.
