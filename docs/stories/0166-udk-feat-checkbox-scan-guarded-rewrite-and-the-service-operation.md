---
id: 0166-udk
title: Checkbox scan, guarded rewrite and the service operation
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-17T15:03:31.810Z"
updated: "2026-12-17T15:37:54.562Z"
started: "2026-12-17T15:37:45.856Z"
completed: "2026-12-17T15:37:54.562Z"
tags:
  - mind-palace
  - checkboxes
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 1
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/markdown/checkboxes.go
      - mind-palace/markdown/checkboxes_test.go
      - mind-palace/service/checkboxes.go
      - mind-palace/service/checkboxes_test.go
      - mind-palace/service/errors.go
      - mind-palace/cli/cli.go
  plans:
    - ["0022-z40", "included", ["1.1"]]
    - ["0021-2yf", "included"]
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

# Checkbox scan, guarded rewrite and the service operation

## Problem Statement

mind-palace can set a checkbox only under a story's Acceptance Criteria; plans and other checklists change only by replacing the whole content.

This is section 1.1 of plan 0022-z40, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

markdown/checkboxes_test.go: `TestCheckboxesInOrder` (content with a plan step `- [ ] **Step 1: A**`, a nested `  * [x] B`, a `+ [~] C`, a fenced ```` ``` ```` block holding `- [ ] fenced`, an ordered `1. [ ] D` and a criterion: indexes 1..4 for A, B, C and the criterion; fenced and ordered items absent; states open, done, not_applicable); `TestSetCheckboxChangesOnlyTheMarker` (every other byte of the content is identical, CRLF line endings kept); `TestSetCheckboxGuard` (expect 'Step 1' when the text is '**Step 1: A**' gives ErrCheckboxChanged; expect '' skips the guard; exact text passes); `TestSetCheckboxUnknownIndex` (0 and len+1 give ErrUnknownCheckbox). service/checkboxes_test.go: `TestSetCheckboxOnAPlan` (create-impl.json, tick a step: stored content changed, `updated` moved); `TestSetCheckboxOnACriterionMatchesSetCriterion` (two stories from one input: SetCheckbox on the criterion's index and SetCriterion on its position give the same content); `TestSetCheckboxErrors` (Conflict, UnknownCheckbox, BadRequest for state 'maybe'); `TestSetCheckboxStampsSession` (WithSession: sessions gains the id).

### 2: Run them and see them fail

`cd mind-palace && go test ./markdown/ ./service/ -run Checkbox`

### 3: Implement

Scan with `Lines` and `checkItemRe`; keep the split on \n so CRLF lines keep their \r (the regex's `.*` keeps it out of Text via TrimSpace). Add the kind to `Kinds`, `HTTPStatus` (400) and cli's exit-code map (16).

### 4: Run the module's checks

`cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 5: Commit

`git commit -s -m "mind-palace: set one checkbox of a plan or story, guarded by its text"`

## Acceptance Criteria

- [x] Checkboxes lists every bullet checklist item outside fenced code, 1-based in document order
- [x] SetCheckbox changes only the marker and refuses when the item's text differs
- [x] The service saves it for both kinds, with Conflict and UnknownCheckbox errors
- [x] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...

## Work Log
