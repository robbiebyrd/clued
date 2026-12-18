---
id: 0187-1c2
title: work says when there is no note; docs and the real render check
purpose: 'Close out plan 0025-tb2: the work template''s empty case, the field reference, and a render of all three templates on this repository.'
type: chor
status: pending
priority: "3"
effort: S
created: "2026-12-18T15:05:54.134Z"
updated: "2026-12-18T15:05:54.134Z"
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

- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`
- [ ] `work` prints `note: none` when no handoff or pinned note exists.
- [ ] `docs/context-templates.md` documents every new field.
- [ ] Rendering prime, git-brief and work on this repository meets every acceptance criterion of plan 0025-tb2.

## Files

- `mind-palace/collect/ctxtmpl/builtin/work.tmpl`
- `docs/context-templates.md`

## Work Log
