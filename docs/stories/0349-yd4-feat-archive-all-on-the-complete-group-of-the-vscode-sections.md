---
id: 0349-yd4
title: Archive All on the Complete group of the VSCode sections
purpose: Archive every complete plan or story of a section in one action instead of one Advance Status per document.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-28T14:49:47.086Z"
updated: "2026-12-28T15:20:00.632Z"
started: "2026-12-28T14:55:58.992Z"
completed: "2026-12-28T15:20:00.632Z"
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
---

# Archive All on the Complete group of the VSCode sections

## Problem Statement

A complete plan or story stays in the Complete group of the VSCode sections until someone archives it, and the only way to do that from the extension is Advance Status on one row at a time. A repository with hundreds of complete stories needs hundreds of clicks.

When a section is grouped by status, the Complete group's row gets an **Archive All** button. It asks first, then moves every document the group lists to `archived` through `set-status`, and reports what the service refused.

**Impact:** Finished work piles up in the list, because clearing it costs one dialog per document.

## Steps

### 1: The command

`archiveComplete` in `src/commands/archiveGroup.ts`: asks the service whether `archived` is a next status of the first document, asks the user to confirm with the count, then runs `set-status <id> archived` for each document (a few at a time; each call is its own process and the service locks per document), under a progress notification that can be cancelled. A refusal does not stop the rest. The section is read again at the end.

### 2: The button

The Complete group's row carries the context value `completeGroup` when the section is grouped by status; `clued.archiveComplete` is an inline `view/item/context` entry for it in trusted workspaces, and is kept out of the command palette.

### 3: Guides

The extension's README (what it writes, untrusted workspaces), `docs/plans-and-stories.md` and `docs/agents/working-on-clued.md` name the button.

### 4: Release

Commit signed off, pull request, and the extension's release from main.

## Acceptance Criteria

- [x] Grouped by status, the Complete group's row of the Plans and the Stories section has an Archive All button; no other group has it, and no group has it under another grouping or in an untrusted workspace.
- [x] The button asks for confirmation with the number of documents before it writes; declining writes nothing.
- [x] Confirmed, every document the group lists is moved to `archived` with `set-status`; with a session chosen that is only the session's documents.
- [x] A document the service refuses does not stop the others: the message gives how many were archived and names the refused ones with the service's own message.
- [x] When the workflow has no move from complete to archived, the command says so and writes nothing.
- [x] The section is read again when the command ends, so the archived documents leave the Complete group.
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run package
- [x] [MANUAL] In VSCode, group Stories by status and press Archive All on Complete: after the confirmation the group empties, and the stories are under Archived when Show/Hide shows it.

## Files

- `vscode-extension/src/commands/archiveGroup.ts` - new: the Archive All command
- `vscode-extension/src/view/provider.ts` - the Complete group's context value
- `vscode-extension/src/extension.ts` - registers the command with VSCode's dialogs and progress
- `vscode-extension/package.json` - the command and its inline menu entry
- `vscode-extension/README.md` - describes the button

## Work Log

### 2026-12-28T15:04:44.065Z - Written test-first: archiveComplete in src/commands/archiveGroup.ts (one transitions call for the first document, a modal confirmation with the count, set-status archived four at a time under a cancellable progress notification, refusals named in list order), the Complete group's context value completeGroup when grouped by status, and clued.archiveComplete as an inline view/item/context entry in trusted workspaces. The real CLI answers story transitions 0338-hpo with archived and in_progress, as the check assumes. Verified with the same runs as 0348-0ts: typecheck clean, 256 tests passed, package built, docs tests ok. Open: the manual check in VSCode, then commit, pull request and release.

### 2026-12-28T15:12:48.221Z - Committed as 5e12bbbd on feat/vscode-show-hide-archive-all, pull request #204 (https://github.com/robbiebyrd/clued/pull/204). The group lists only documents whose status and type Show/Hide does not hide, so Archive All leaves a hidden type's documents alone. Open: the manual check in VSCode, the merge and the extension's release.

### 2026-12-28T15:19:16.910Z - Merged: pull request #204 landed on main as f98bc74d (checks green: extension check, dco, docs, CodeQL). The VSCode extension workflow on main then released clued-vscode 1.3.0 (9e581d7f, tag clued-vscode-v1.3.0, GitHub release with clued-vscode-1.3.0.vsix). Still open: the manual check in VSCode.

### 2026-12-28T15:19:58.550Z - Manual check done by Robbie Byrd on 2026-12-28: Archive All works in VSCode. Complete: released in clued #204 and clued-vscode 1.3.0.
