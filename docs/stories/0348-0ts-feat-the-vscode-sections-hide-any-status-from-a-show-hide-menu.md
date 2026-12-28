---
id: 0348-0ts
title: The VSCode sections hide chosen statuses and types from a Show/Hide menu
purpose: Let a reader of the Plans and Stories sections leave out the statuses they do not want to see, not only Archived.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-28T14:49:45.817Z"
updated: "2026-12-28T15:19:58.226Z"
started: "2026-12-28T14:50:01.125Z"
completed: "2026-12-28T15:19:58.226Z"
tags:
  - vscode
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
---

# The VSCode sections hide chosen statuses and types from a Show/Hide menu

## Problem Statement

The Plans and Stories sections of the VSCode extension can hide only archived documents, with the Show/Hide Archived button. Every other status is always listed, so a repository with hundreds of complete stories shows them all, and there is no way to leave Complete or Rejected out of the list, or every Chore.

The button becomes **Show/Hide…** and opens one list of the kind's statuses and types in which several can be checked; a document whose status or type is checked is left out of the section. Archived is one entry of that list, hidden by default as before, and still shown in its own last group.

**Impact:** The list a person works from is buried under finished work, and the only filter the sections have covers one status.

## Steps

### 1: The view state holds the hidden statuses and types

`ViewState.hiddenStatuses` replaces `showArchived`, with `hiddenTypes` beside it (empty until a type is checked). `loadState` reads a stored `showArchived` as hidden `archived` or nothing, and `clued.showArchived` stays the default of a section that has chosen nothing. `buildGroups` leaves out every document whose status or type is hidden.

### 2: The Show/Hide menu

`clued.plans.showHide` and `clued.stories.showHide` replace the `toggleArchived` commands: a quick pick with `canPickMany` in two parts under separators, Status and Type: the kind's configured statuses and types (plus any other a document or the stored state carries), the hidden ones checked. The CLI is asked again only when Archived changes, because archived documents are listed on request.

### 3: Counts and the empty section

The Sessions rows count the documents the sections list, and a section that hidden statuses or types empty says so in its message.

### 4: Guides

The extension's README (buttons table, settings), `docs/plans-and-stories.md` and `docs/agents/working-on-clued.md` describe the menu.

### 5: Release

Commit signed off, pull request, and the extension's release from main.

## Acceptance Criteria

- [x] The button of each section is titled Show/Hide… and opens a list of that kind's statuses in configured order, where several can be checked and the hidden ones are checked already.
- [x] The documents of a checked status are in no group of the section; unchecking it lists them again. Archived, when not hidden, is still a last group of its own.
- [x] A section that stored `showArchived` before the change keeps that choice, and a section that chose nothing follows `clued.showArchived`.
- [x] Each section keeps its own hidden statuses per workspace.
- [x] A section whose documents are all hidden says that Show/Hide hides them, not that the workspace has no plans or stories.
- [x] A Sessions row counts only the documents the sections list.
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run package
- [x] [MANUAL] In VSCode, check Complete in the Stories section's Show/Hide menu: the Complete group leaves the section, and comes back when unchecked.
- [x] The same list has a Type part with the kind's types in configured order; a document whose type is checked is in no group, the Archived group included, and a checked type stays checked per section and workspace.

## Files

- `vscode-extension/src/model/hidden.ts` - new: the hidden statuses and types of a view, and the menu's entries
- `vscode-extension/src/model/types.ts` - `ViewState.hiddenStatuses` and `hiddenTypes` replace `showArchived`
- `vscode-extension/src/model/group.ts` - hidden statuses and types are in no group
- `vscode-extension/src/view/state.ts` - loads and migrates the stored state
- `vscode-extension/src/view/provider.ts` - the listed documents and the hidden count
- `vscode-extension/src/extension.ts` - the Show/Hide command, the counts and the message
- `vscode-extension/package.json` - commands, menus and the setting's description
- `vscode-extension/README.md` - the buttons table and the settings

## Work Log

### 2026-12-28T14:55:57.803Z - Steps 1 to 3 written test-first in vscode-extension: ViewState.hidden replaces showArchived (a stored showArchived is read as hidden archived or nothing), buildGroups leaves hidden statuses out, clued.plans.showHide and clued.stories.showHide open a canPickMany quick pick, the Sessions counts follow the listed documents, and an emptied section says Show/Hide hides its documents. npm run typecheck clean; test/extension.test.ts 52 passed, hidden, group and state tests 25 passed.

### 2026-12-28T15:04:30.839Z - Guides updated (vscode-extension/README.md, docs/plans-and-stories.md, docs/agents/working-on-clued.md). Verified: npm run typecheck clean, npm test 256 passed in 21 files (218 before), npm run package built clued-vscode-1.2.1.vsix, go test ./plugin/ -run 'TestDocs|TestHeadingSlugs' ok. Three deliberate breaks (refresh on every menu change, counts over every loaded document, no all-hidden message) each failed a test and were reverted. Open: the manual check in VSCode, then commit, pull request and release.

### 2026-12-28T15:11:41.514Z - Scope widened on the user's answer (statuses and types): the menu is one quick pick with a Status part and a Type part under separators, ViewState holds hiddenStatuses and hiddenTypes, and a document is left out when its status or its type is checked. Each item carries its field, so a status and a type of one name are not mixed up. Verified again: npm run typecheck clean, npm test 260 passed in 21 files, npm run package built, go test -count=1 ./plugin/ -run 'TestDocs|TestHeadingSlugs' ok.

### 2026-12-28T15:12:47.787Z - Committed as 5e12bbbd on feat/vscode-show-hide-archive-all, pull request #204 (https://github.com/robbiebyrd/clued/pull/204). Open: the manual check in VSCode, the merge and the extension's release.

### 2026-12-28T15:19:16.474Z - Merged: pull request #204 landed on main as f98bc74d (checks green: extension check, dco, docs, CodeQL). The VSCode extension workflow on main then released clued-vscode 1.3.0 (9e581d7f, tag clued-vscode-v1.3.0, GitHub release with clued-vscode-1.3.0.vsix); the changelog lists it as one feature. Still open: the manual check in VSCode.

### 2026-12-28T15:19:57.093Z - Manual check done by Robbie Byrd on 2026-12-28: the Show/Hide menu works in VSCode. Complete: released in clued #204 and clued-vscode 1.3.0.
