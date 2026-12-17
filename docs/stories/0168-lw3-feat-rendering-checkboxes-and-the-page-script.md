---
id: 0168-lw3
title: Rendering checkboxes and the page script
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-17T15:03:41.152Z"
updated: "2026-12-17T15:38:03.048Z"
started: "2026-12-17T15:37:48.313Z"
completed: "2026-12-17T15:38:03.048Z"
tags:
  - vscode
  - extension
  - preview
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 3
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/src/preview/checkboxes.ts
      - vscode-extension/test/checkboxes.test.ts
      - vscode-extension/src/preview/page.ts
      - vscode-extension/media/preview.js
      - vscode-extension/media/preview.css
      - vscode-extension/test/page.test.ts
      - vscode-extension/test/previewScript.test.ts
  plans:
    - ["0022-z40", "included", ["2.1"]]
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

# Rendering checkboxes and the page script

## Problem Statement

The preview shows [ ] and [x] as text.

This is section 2.1 of plan 0022-z40, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

checkboxes.test.ts: `scanCheckboxes matches the Go scan` (the same content as TestCheckboxesInOrder: indexes, lines, states, texts). page: `task items render as checkboxes with their index and text` (`- [ ] **Step 1: A**` gives an input with data-checkbox="1" and data-text="**Step 1: A**" followed by bold 'Step 1: A'; `[x]` checked); `checkboxes are disabled unless enabled`; `[~] is disabled and marked na`; `a fenced [ ] and an ordered 1. [ ] stay text`; `text with quotes and <tags> is escaped in data-text`; `a dropped title H1 does not shift the indexes`. previewScript: `a checkbox change posts checkbox and disables the box`; `checkboxFailed puts the box back and enables it`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/checkboxes.test.ts test/page.test.ts test/previewScript.test.ts`

### 3: Implement

A markdown-it core rule after `inline`: for each `list_item_open` whose `map[0]` is a scanned line, the first `inline` token inside it loses its `[ ] ` prefix from the first text child, and a `checkbox` token is inserted before it; a renderer rule `checkbox` writes the input. preview.js: a `change` listener on `input.task` posts and disables; the message handler handles `checkboxFailed`. preview.css: the box sits in the list item's bullet position (list-style none on `li.task-item`).

### 4: Run them and see them pass

`cd vscode-extension && npm run typecheck && npm test && npm run build`

### 5: Commit

`git commit -s -m "vscode-extension: render task items as checkboxes"`

## Acceptance Criteria

- [x] Task items render as checkboxes whose indexes match mind-palace's
- [x] Fenced and ordered items stay text; [~] is disabled
- [x] The page posts a click and can put a box back
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run build

## Work Log
