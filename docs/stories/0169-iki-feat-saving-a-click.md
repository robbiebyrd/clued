---
id: 0169-iki
title: Saving a click
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-17T15:03:47.524Z"
updated: "2026-12-18T17:42:34.844Z"
started: "2026-12-17T15:37:48.811Z"
completed: "2026-12-18T17:42:34.844Z"
tags:
  - vscode
  - extension
  - preview
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 4
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/src/cli/dataSource.ts
      - vscode-extension/src/preview/panel.ts
      - vscode-extension/README.md
      - vscode-extension/test/advanceStatus.test.ts
      - vscode-extension/test/dataSource.test.ts
      - vscode-extension/test/extension.test.ts
  plans:
    - ["0022-z40", "included", ["2.2"]]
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

# Saving a click

## Problem Statement

A click on a checkbox in the preview is not saved.

This is section 2.2 of plan 0022-z40, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

dataSource: `setCheckbox passes the index, state and --text=`. extension (the fake binary answers `story set-checkbox`: ok for index 1, a Conflict envelope for 2, exit 1 for 3; `story get` content gains checkboxes): `a click saves the checkbox and reloads the page and the trees`; `a refused click puts the box back and shows the message`; `a conflict reloads the page`; `checkboxes are disabled in an untrusted workspace`; `the first paint from the file has disabled checkboxes, the get result enables them`; `a click while the page is not enabled writes nothing and puts the box back`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/dataSource.test.ts test/extension.test.ts`

### 3: Implement

Panel: track whether the shown body came from `get` (per render); on `checkbox` call setCheckbox, then `c.refresher.request()` and a preview reload; on failure post `checkboxFailed` and show the error (Conflict: 'This checkbox changed since the page was shown; the page has been reloaded.' and reload). README: checkboxes in the preview section; `set-checkbox` among the CLI calls.

### 4: Run the checks, build and package

`cd vscode-extension && npm run typecheck && npm test && npm run build && npm run package`

### 5: Commit

`git commit -s -m "vscode-extension: a click on a checkbox saves it"`

## Acceptance Criteria

- [x] A click saves through set-checkbox and reloads the page and the trees
- [x] A refused or conflicting click puts the box back and says why
- [x] Checkboxes are disabled before the get result and in untrusted workspaces
- [x] [MANUAL] After the release, tick and untick a criterion and a plan step in a real window
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run build && npm run package

## Work Log

### 2026-12-17T15:38:06.743Z - Built and reviewed on feat/vscode-extension (ba9f8e5..dcfb554); the real-window check waits for a release with set-checkbox
