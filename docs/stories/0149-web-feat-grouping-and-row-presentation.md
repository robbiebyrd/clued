---
id: 0149-web
title: Grouping and row presentation
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-15T21:26:32.525Z"
updated: "2026-12-15T21:45:53.696Z"
started: "2026-12-15T21:45:47.606Z"
completed: "2026-12-15T21:45:53.696Z"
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
      - vscode-extension/src/model/group.ts
      - vscode-extension/src/model/rows.ts
      - vscode-extension/test/group.test.ts
      - vscode-extension/test/rows.test.ts
  plans:
    - ["0016-1wn", "included", ["1.3"]]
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
  "6":
    status: pending
---

# Grouping and row presentation

## Problem Statement

The views need groups (including by plan, Unplanned and a separate Archived group) and rows that show status at a glance.

This is section 1.3 of plan 0016-1wn, which holds the exact types, signatures, test names and constraints every story shares.

## Steps

### 1: Write the failing group tests

`groups follow the configured order and omit empty ones` (status grouping, counts); `group none gives one '__all' group`; `a story with two included plans appears in both plan groups`; `stories with no plan go to 'Unplanned' after the plan groups`; `plan groups order by id and are labelled 'id · title', or the id when the title is unknown`; `archived documents are in no normal group`; `showArchived adds a last 'Archived' group sorted by the view's sort`; `no Archived group when it would be empty or showArchived is off`; `an empty value groups under 'No <field>' after known and unknown values` (effort '' gives 'No effort'); `rows inside each group follow the view's sort`.

### 2: Write the failing row tests

`row ids are unique across groups` (0130-9ob under '0014-tqk' and '0013-r1f' gives two different ids: `${groupKey}/${kind}/${id}`); `description is id, priority label and effort joined by ' · ', skipping empties` ('0130-9ob · P3 · S', and '0130-9ob · P3' without effort); `tooltip lists title, status, type, priority, effort, tags, milestone, due date, created, updated and, for stories, plans, skipping empty fields`; `statusIcon maps the defaults and falls back for unknown values`; `groupRow shows the count as description`.

### 3: Run them and see them fail

`cd vscode-extension && npx vitest run test/group.test.ts test/rows.test.ts`

### 4: Implement group.ts and rows.ts

Icon table (codicon, theme colour): pending circle-outline/disabledForeground; validated pass/charts.blue; ready circle-filled/charts.blue; in_progress sync/charts.yellow; complete pass-filled/charts.green; blocked error/charts.red; rejected circle-slash/charts.red; archived archive/disabledForeground; anything else question/foreground. The only hard-coded status names in the extension are these keys.

### 5: Run them and see them pass

`cd vscode-extension && npm run typecheck && npm test`

### 6: Commit

`git commit -s -m "vscode-extension: group documents and describe tree rows"`

## Acceptance Criteria

- [x] A story with two included plans appears under both, with distinct row ids
- [x] Archived documents appear only in a last Archived group, and only when showArchived is on
- [x] Row description is id, priority and effort; the status icon falls back for unknown statuses
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test`

## Files

- `vscode-extension/src/model/group.ts` - new
- `vscode-extension/src/model/rows.ts` - new
- `vscode-extension/test/group.test.ts` - tests
- `vscode-extension/test/rows.test.ts` - tests

## Work Log
