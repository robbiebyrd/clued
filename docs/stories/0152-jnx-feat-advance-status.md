---
id: 0152-jnx
title: Advance Status
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-15T21:26:35.808Z"
updated: "2026-12-15T21:46:20.576Z"
started: "2026-12-15T21:46:11.195Z"
completed: "2026-12-15T21:46:20.576Z"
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
      - vscode-extension/src/commands/advanceStatus.ts
      - vscode-extension/src/extension.ts
      - vscode-extension/package.json
      - vscode-extension/test/advanceStatus.test.ts
  plans:
    - ["0016-1wn", "included", ["3.2"]]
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

# Advance Status

## Problem Statement

A document's status can only be changed by hand-written CLI or MCP calls; the tree should offer the workflow's next statuses.

This is section 3.2 of plan 0016-1wn, which holds the exact types, signatures, test names and constraints every story shares.

## Steps

### 1: Write the failing tests

With a fake DataSource and Ui: `the pick lists exactly the returned transitions, in order, labelled from the config with the name as description` (complete gives ['Archived','In Progress']); `a choice calls setStatus(kind, id, choice), then refresh, and returns 'moved'`; `a dismissed pick writes nothing, does not refresh and returns 'cancelled'`; `no transitions shows info '<id> has no next status from <status label>.' and no pick`; `a refused move shows error 'Could not move <id> to <label>: <message>', refreshes once and returns 'failed'`; `a failed transitions call shows error 'Could not read the next statuses of <id>: <message>' and returns 'failed'`; `a second call for the same document while one runs returns 'busy' without calling transitions`; `the in-flight key is released after success and failure`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/advanceStatus.test.ts`

### 3: Implement advanceStatus.ts

In-flight key `${kind}:${id}`, released in finally.

### 4: Wire the command

package.json: command `clued.advanceStatus` titled `Advance Status`, icon `$(arrow-right)`, in `view/item/context` group `inline` with `when` `(view == clued.plans || view == clued.stories) && viewItem == doc && isWorkspaceTrusted`; hide it from the command palette. extension.ts: the Ui over `window.showQuickPick`, `showInformationMessage`, `showErrorMessage`, wrapped in `window.withProgress({ location: { viewId } })`; `refresh` awaits the Refresher's `idle()` after `request()`. Doc tree items get `contextValue` `doc`.

### 5: Run the checks and build

`cd vscode-extension && npm run typecheck && npm test && npm run build`

### 6: Commit

`git commit -s -m "vscode-extension: advance a plan's or story's status from the tree"`

## Acceptance Criteria

- [x] The pick lists exactly the CLI's transitions, labelled from the config
- [x] A refusal shows the service's message; a dismissed pick writes nothing
- [x] A second click while a move runs does nothing
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Files

- `vscode-extension/src/commands/advanceStatus.ts` - new
- `vscode-extension/src/extension.ts` - changed
- `vscode-extension/package.json` - changed
- `vscode-extension/test/advanceStatus.test.ts` - tests

## Work Log
