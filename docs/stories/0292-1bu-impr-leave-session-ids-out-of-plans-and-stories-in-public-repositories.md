---
id: 0292-1bu
title: Leave session ids out of plans and stories in public repositories
purpose: A committed Markdown file in a public repository names no captured session.
type: impr
status: complete
priority: "2"
created: "2026-12-23T14:14:23.414Z"
updated: "2026-12-23T16:37:03.891Z"
started: "2026-12-23T14:14:26.564Z"
completed: "2026-12-23T16:37:03.891Z"
tags:
  - plans
  - privacy
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    'Pull request #129': https://github.com/robbiebyrd/clued/pull/129
    'Pull request #132': https://github.com/robbiebyrd/clued/pull/132
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Leave session ids out of plans and stories in public repositories

## Problem Statement

Every write to a plan or story by an agent adds the session's id to the `sessions` front matter field, and the file is then committed. In a public repository that publishes an id which only the author's own capture needs. The VS Code panel's session filter is the field's one reader.

## Steps

### 1: The setting

A key with `auto` (the default), `always` and `never`. `auto` writes the id when the repository has no remote or is known to be private, and leaves it out when it is public or its visibility is not known.

### 2: Finding out the visibility

The answer is asked once and kept outside the repository. A plan or story write never waits long for it and never fails because of it.

### 3: Documentation

PROTOCOL.md, the configuration guide, and what the panel's session filter shows without the field.

## Acceptance Criteria

- [x] VERIFY: a test for each of `auto`, `always` and `never`, and for a public, a private, an unknown and a missing remote
- [x] VERIFY: ids already in a file stay as they are
- [x] VERIFY: a write in a repository whose visibility cannot be asked succeeds, without the id and without a long wait
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:14:29.060Z - The owner asked for this on 2026-12-23. When the visibility is not known the id is left out, because a missing id costs a filter and a published one cannot be taken back.

### 2026-12-23T15:56:12.029Z - 2026-12-23: PR #129 passed CI; an independent recheck of the write path runs before the merge.

### 2026-12-23T15:59:09.630Z - 2026-12-23: the recheck found nothing that blocks the merge and three small gaps: a hand edit without a local record lost during the visibility question, a cancelled operation that still wrote, and GIT_DIR deciding which repository is judged. All three are corrected before the merge.

### 2026-12-23T16:33:18.673Z - 2026-12-23: PR #129 is merged and released in v1.2.60. The corrections of the three gaps follow in PR #132; the story stays open until it is merged.

### 2026-12-23T16:36:56.935Z - Merged in PR #129 and PR #132 (2026-12-23). Tests cover auto, always and never and each kind of remote; an independent check with the real CLI and MCP server confirmed that ids already in a file stay and that a hanging gh delays a write by about 2 s at most. The full race suite passes.
