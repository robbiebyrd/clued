---
id: 0185-c44
title: A memory roll-up block never ends on an empty heading
purpose: Roll-up notes in the prime bundle should carry content, not dangling headings.
type: bugs
status: pending
priority: "4"
effort: XS
created: "2026-12-18T15:05:52.280Z"
updated: "2026-12-18T15:05:52.280Z"
tags:
  - memory
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  specs:
    - docs/plans/0024-g0c-dsgn-context-report-accuracy.md
  plans:
    - ["0025-tb2", "included", ["4"]]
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

# A memory roll-up block never ends on an empty heading

## Problem Statement

`extractNotes` keeps the first 8 lines of each note, headings included, so blocks in the recent roll-up end on `Files edited:` with nothing under it.

**Issue:** mind-palace/session/summary/extract.go:284

## Steps

### 1: Failing test

`TestExtractNotesNeverEndsOnAHeading` with the exact expected output from plan 0025-tb2, 4.2.

### 2: Implement

Drop trailing heading lines (from `#` headings, or non-bullet lines ending in `:`) from each kept block.

### 3: Verify and commit

`go test -race ./session/summary/ ./session/memory/`, gofmt, vet; signed-off commit.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./session/summary/ ./session/memory/`
- [ ] No block of an extract roll-up ends on a heading line.

## Files

- `mind-palace/session/summary/extract.go`

## Work Log
