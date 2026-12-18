---
id: 0187-1c2
title: work says when there is no note; docs and the real render check
purpose: 'Close out plan 0025-tb2: the work template''s empty case, the field reference, and a render of all three templates on this repository.'
type: chor
status: complete
priority: "3"
effort: S
created: "2026-12-18T15:05:54.134Z"
updated: "2026-12-18T15:41:04.423Z"
started: "2026-12-18T15:40:43.983Z"
completed: "2026-12-18T15:41:04.423Z"
tags:
  - context
  - docs
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  specs:
    - docs/plans/0024-g0c-dsgn-context-report-accuracy.md
  plans:
    - ["0025-tb2", "included", ["6"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# work says when there is no note; docs and the real render check

## Problem Statement

`work` prints nothing when there is no handoff or pinned note, though its description promises one; `docs/context-templates.md` must describe the fields the other stories add.

## Steps

### 1: work prints note: none

Test and template change (plan 0025-tb2, 6.1).

### 2: Documentation

`.Git.BaseRef`, `.Clued.Account`/`Token`, `.PR.Closed*`, BUILD subdirectories, the git-brief example.

### 3: Full suite and render check

`go test -race ./...` (with and without MongoDB) and `context render` of prime, git-brief and work on this repository against every acceptance criterion of plan 0025-tb2.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`
- [x] `work` prints `note: none` when no handoff or pinned note exists.
- [x] `docs/context-templates.md` documents every new field.
- [x] Rendering prime, git-brief and work on this repository meets every acceptance criterion of plan 0025-tb2.

## Files

- `mind-palace/collect/ctxtmpl/builtin/work.tmpl`
- `docs/context-templates.md`

## Work Log

### 2026-12-18T15:40:57.468Z - e786cf5: work prints "note: none" when memory is fresh and holds no handoff or pinned note (nothing when memory is unavailable); docs for BUILD, .PR and work. gofmt and vet clean; go test -race ./... passes without MongoDB, and the Mongo-backed packages pass against a MongoDB on 127.0.0.1:27031 (port 27017 accepts TCP but answers no MongoDB protocol). Rendered prime, git-brief and work on this repository; every acceptance criterion of 0025-tb2 holds.
