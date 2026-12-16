---
id: 0148-b0c
title: Sorting
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-15T21:26:30.644Z"
updated: "2026-12-15T21:45:44.682Z"
started: "2026-12-15T21:45:37.379Z"
completed: "2026-12-15T21:45:44.682Z"
tags:
  - vscode
  - extension
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 1
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/src/model/sort.ts
      - vscode-extension/test/sort.test.ts
  plans:
    - ["0016-1wn", "included", ["1.2"]]
    - ["0015-x6g", "included"]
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

# Sorting

## Problem Statement

Rows need to sort by ten front matter fields, with workflow order for vocabulary fields and empty values last.

This is section 1.2 of plan 0016-1wn, which holds the exact types, signatures, test names and constraints every story shares.

## Steps

### 1: Write the failing tests

`status follows the configured order` (asc: pending, validated, ready, in_progress, complete, blocked, rejected, archived); `priority asc and desc` ('0' first asc, '5' first desc); `effort XS<S<M<L<XL`; `empty values sort last in both directions` (effort '', milestone '', due_date '', tags []); `unknown values follow the known ones alphabetically` (statuses 'zeta' and 'alpha' after 'archived', 'alpha' first); `tags compare by first tag then the joined list` (['a'] < ['a','b'] < ['b']); `created and updated compare as ISO strings`; `order is numeric` (2 before 10); `ties break by id ascending in both directions`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/sort.test.ts`

### 3: Implement sortDocs

Vocabulary fields (type, status, priority, effort) rank by index in `cfg`; unknown values rank after all known ones, alphabetically. Direction flips the comparison of non-empty values only; empties always go last; the id tie-break never flips.

### 4: Run them and see them pass

`cd vscode-extension && npm run typecheck && npm test`

### 5: Commit

`git commit -s -m "vscode-extension: sort documents by any front matter field"`

## Acceptance Criteria

- [x] Every sort field orders correctly in both directions, empties last and ties by id
- [x] Status, type, priority and effort follow the configured order; unknown values follow the known ones alphabetically
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test`

## Files

- `vscode-extension/src/model/sort.ts` - new
- `vscode-extension/test/sort.test.ts` - tests

## Work Log
