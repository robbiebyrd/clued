---
id: 0151-sb1
title: Tree views, view state and refresh
type: feat
status: complete
priority: "3"
effort: L
created: "2026-12-15T21:26:35.163Z"
updated: "2026-12-15T21:46:36.450Z"
started: "2026-12-15T21:46:03.557Z"
completed: "2026-12-15T21:46:36.450Z"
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
      - vscode-extension/src/view/state.ts
      - vscode-extension/src/view/refresher.ts
      - vscode-extension/src/view/files.ts
      - vscode-extension/src/view/provider.ts
      - vscode-extension/src/extension.ts
      - vscode-extension/media/clued.svg
      - vscode-extension/package.json
      - vscode-extension/test/state.test.ts
      - vscode-extension/test/refresher.test.ts
      - vscode-extension/test/files.test.ts
  plans:
    - ["0016-1wn", "included", ["3.1"]]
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
  "7":
    status: pending
---

# Tree views, view state and refresh

## Problem Statement

The model and data source need Plans and Stories views with toolbar actions, persisted state, file watching and error states.

This is section 3.1 of plan 0016-1wn, which holds the exact types, signatures, test names and constraints every story shares.

## Steps

### 1: Write the failing tests

state: `defaults are group status, sort order, asc, showArchived from the setting`; `stored values round-trip per view`; `an invalid stored value falls back to its default` (group 'plan' in the plans view). refresher (vitest fake timers): `five requests within the debounce run the task once`; `a request while the task runs gives exactly one more run after it`; `two runs never overlap`; `a failing task does not stop later requests`. files: `resolveFile joins root, dir and path`; `an archived document not found there is looked up under <dir>/archive/<basename>`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/state.test.ts test/refresher.test.ts test/files.test.ts`

### 3: Implement state.ts, refresher.ts and files.ts

Debounce 300 ms.

### 4: Contribute the views and commands in package.json

`viewsContainers.activitybar` id `clued`, title `Clued`, icon `media/clued.svg` (a simple monochrome 24x24 SVG); views `clued.plans` (Plans) and `clued.stories` (Stories); `viewsWelcome` for both: `No plans or stories in this workspace.`; per-view `view/title` buttons: Group By ($(list-tree)), Sort By ($(list-ordered)), Reverse Sort ($(arrow-swap)), Show/Hide Archived ($(archive)), Refresh ($(refresh)); configuration `clued.binaryPath` (string, '') and `clued.showArchived` (boolean, false; the default for a view's state); `capabilities.untrustedWorkspaces` `{ supported: 'limited', restrictedConfigurations: ['clued.binaryPath'] }`.

### 5: Implement provider.ts and extension.ts

Root: the first workspace folder holding mind-palace.config.yaml, mind-palace.config.json, docs/plans or docs/stories; none leaves the views empty for the welcome text; with several folders the view's `description` is the folder name. No binary: `view.message` `mind-palace was not found. Set clued.binaryPath.` A refresh runs `config()` then both `list()` calls in parallel (the plans list also gives the plan titles for story grouping); a failure becomes one error row `Could not load: <message>` whose click runs the view's refresh, and the stderr goes to an output channel `Clued`. Group nodes start expanded except Archived (collapsed). Doc rows open `resolveFile(...)` with `vscode.open`. Group By and Sort By are quick picks of the allowed fields with `$(check)` on the current one; every state change saves and re-renders without calling the CLI. Watchers on `<root>/<dir>/**/*.md` for both kinds and on the config files call `request()`; so do workspace folder changes.

### 6: Run the checks and build

`cd vscode-extension && npm run typecheck && npm test && npm run build`

### 7: Commit

`git commit -s -m "vscode-extension: Plans and Stories tree views with grouping, sorting and refresh"`

## Acceptance Criteria

- [x] Plans and Stories views load this repository's documents in their own activity-bar container
- [x] Group By, Sort By, Reverse Sort and Show/Hide Archived change the view and survive a reload
- [x] Bursts of file changes give one refresh and refreshes never overlap
- [x] A load failure shows one error row that retries on click
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Files

- `vscode-extension/src/view/state.ts` - new
- `vscode-extension/src/view/refresher.ts` - new
- `vscode-extension/src/view/files.ts` - new
- `vscode-extension/src/view/provider.ts` - new
- `vscode-extension/src/extension.ts` - new
- `vscode-extension/media/clued.svg` - new
- `vscode-extension/package.json` - changed
- `vscode-extension/test/state.test.ts` - tests
- `vscode-extension/test/refresher.test.ts` - tests
- `vscode-extension/test/files.test.ts` - tests

## Work Log
