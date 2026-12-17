---
id: 0161-8et
title: The sessions field, service-managed and stamped on save
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-16T18:09:42.820Z"
updated: "2026-12-16T18:37:09.810Z"
started: "2026-12-16T18:10:26.104Z"
completed: "2026-12-16T18:37:09.810Z"
tags:
  - mind-palace
  - sessions
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 1
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/model/model.go
      - mind-palace/schema/plan.schema.json
      - mind-palace/schema/story.schema.json
      - mind-palace/kind/kind.go
      - mind-palace/service/service.go
      - mind-palace/service/documents.go
      - mind-palace/store/storetest/storetest.go
      - mind-palace/ops/documents.go
      - mind-palace/service/sessions_test.go
      - mind-palace/schema/schema_test.go
  plans:
    - ["0020-bnk", "included", ["1.1"]]
    - ["0019-5fs", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
---

# The sessions field, service-managed and stamped on save

## Problem Statement

Plan and story front matter has no record of which Claude Code session wrote a document.

This is section 1.1 of plan 0020-bnk, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

service/sessions_test.go over memstore with a fixed clock: `TestCreateStampsSession` (WithSession('352f2a42-91c8-4af2-a448-4a4af0bcfac6'): created doc has Sessions == [that id]); `TestEveryWriteStampsOnce` (two setters and an Update by the same palace leave exactly one entry); `TestSecondSessionAppends` (a second palace over the same store with id 'bbbbbbbb-0000' appends: [first, second] in that order); `TestReadsNeverStamp` (Get, List, Validate on a doc written without a session leave Sessions nil and `updated` unchanged); `TestNoSessionNoStamp` (no option, or WithSession('') or WithSession('bad id!'), gives nil Sessions); `TestCreateInputCannotSetSessions` (input frontMatter.sessions ['cccccccc-1'] with no session: stored nil; with a session: only the session); `TestPatchCannotChangeSessions` (PatchFrontMatter {sessions: []} gives KindImmutableField); `TestUpdateKeepsSessions` (Update with a whole document whose front matter has other sessions keeps the stored list). schema_test: `TestSessionsField` (both kinds accept ['352f2a42-91c8-4af2-a448-4a4af0bcfac6'], reject a duplicate, an empty string and 'a b').

### 2: Run them and see them fail

`cd mind-palace && go test ./service/ ./schema/ -run 'Session|Stamp|Sessions'`

### 3: Implement

Schema property in both files after `order`: `"sessions": { "type": "array", "uniqueItems": true, "items": { "type": "string", "pattern": "^[A-Za-z0-9-]{8,64}$" }, "description": "Ids of the Claude Code sessions that wrote this document, in the order they first wrote it. Managed by the service; omitted when empty." }`. `save` appends `p.session` before `check` when non-empty and absent. `Create` sets `fm.Sessions = nil` before saving. `storetest` fixture gains `Sessions: []string{"352f2a42-91c8-4af2-a448-4a4af0bcfac6"}` and its round-trip assertion checks it. `ops/documents.go` patch description lists `sessions` among the managed fields.

### 4: Run the module's checks

`cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 5: Commit

`git commit -s -m "mind-palace: a sessions front matter field, stamped by the writing session"`

## Acceptance Criteria

- [x] Every write by a palace with a session appends its id once; reads never stamp
- [x] Create ignores input sessions, patch rejects them, update keeps the stored list
- [x] Both schemas accept the field and reject duplicates and malformed ids
- [x] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...

## Work Log
