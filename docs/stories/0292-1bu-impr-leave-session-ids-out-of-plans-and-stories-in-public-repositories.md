---
id: 0292-1bu
title: Leave session ids out of plans and stories in public repositories
purpose: A committed Markdown file in a public repository names no captured session.
type: impr
status: in_progress
priority: "2"
created: "2026-12-23T14:14:23.414Z"
updated: "2026-12-23T14:14:29.060Z"
started: "2026-12-23T14:14:26.564Z"
tags:
  - plans
  - privacy
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: in_progress
  "2":
    status: pending
  "3":
    status: pending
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

- [ ] VERIFY: a test for each of `auto`, `always` and `never`, and for a public, a private, an unknown and a missing remote
- [ ] VERIFY: ids already in a file stay as they are
- [ ] VERIFY: a write in a repository whose visibility cannot be asked succeeds, without the id and without a long wait
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-23T14:14:29.060Z - The owner asked for this on 2026-12-23. When the visibility is not known the id is left out, because a missing id costs a filter and a published one cannot be taken back.
