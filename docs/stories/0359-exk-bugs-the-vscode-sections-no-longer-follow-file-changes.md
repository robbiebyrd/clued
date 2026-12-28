---
id: 0359-exk
title: The VSCode sections no longer refresh when a plan or story file changes
purpose: Make the Plans and Stories sections follow file changes again, and find a document's file, now that mind-palace config reports the directories as absolute paths.
type: bugs
status: complete
priority: "2"
effort: S
created: "2026-12-28T17:23:39.607Z"
updated: "2026-12-28T18:04:57.242Z"
started: "2026-12-28T17:25:31.575Z"
completed: "2026-12-28T18:04:57.242Z"
tags:
  - vscode
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    pull_request: https://github.com/robbiebyrd/clued/pull/216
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

# The VSCode sections no longer refresh when a plan or story file changes

## Problem Statement

The Plans and Stories sections of the VSCode extension are meant to refresh by themselves when a `.md` file under the plans or stories directory is created, changed or deleted. They no longer do: a status an agent sets shows only after a press on Refresh.

The extension builds its file watchers and its file paths from `dir` of `mind-palace config`, and reads that value as a path relative to the workspace folder. Since plugin v1.2.48 (commit `0bedcdcc`, 2026-12-22) the command prints an absolute path (`/home/…/docs/plans`). The watcher's pattern `<dir>/**/*.md` is matched against paths relative to the workspace folder, so with an absolute `dir` it matches no file, and `join(root, dir, path)` names a file that does not exist.

No test saw it: the fixture `test/fixtures/config.json` was recorded with the relative `docs/plans`, and the test stand-in for `createFileSystemWatcher` does nothing.

**Issue:** `vscode-extension/src/extension.ts:317` builds `${config.plan.dir}/**/*.md` for a `RelativePattern` of the workspace folder; `vscode-extension/src/view/files.ts:13` does `join(root, dir, rel)`.

**Impact:** The sections show stale statuses until Refresh is pressed. Open as Text opens a path that does not exist, the preview cannot show the file's body before the store answers, and a link from one document to another's file is not recognised.

## Steps

### 1: The tests answer as today's binary does

The fake `mind-palace` of `test/extension.test.ts` prints absolute directories unless a test asks for the relative ones of an older binary, and the `vscode` stand-in records the watchers and delivers a file event only to a watcher whose pattern matches the path relative to its base, as VSCode does.

### 2: One reading of the directory

`dir` is resolved against the workspace folder (absolute stays, relative is joined) in one place, used by `resolveFile` and by the watchers. A directory inside the workspace folder is watched as `<relative dir>/**/*.md` of the folder, one outside it by its own path.

### 3: Guides

The extension's README says what is watched; `docs/agents/working-on-clued.md` if it describes the watchers.

### 4: Release

Commit signed off, pull request, and the extension's release from main.

## Acceptance Criteria

- [x] With a `config` answer whose directories are absolute, a `.md` file created, changed or deleted under the plans or the stories directory reads both sections again.
- [x] With the relative directories of a binary older than v1.2.48 the same holds.
- [x] A directory outside the workspace folder is watched by its own path.
- [x] Open as Text, from a row and from the preview, opens `<dir>/<path>` for an absolute and for a relative directory, and the preview shows the file's body before the store answers.
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run package

## Files

- `vscode-extension/src/view/files.ts` - the directory of a kind, absolute or relative to the workspace folder
- `vscode-extension/src/view/watch.ts` - new: what to watch for a configuration
- `vscode-extension/src/extension.ts` - the watchers are built from the watch targets
- `vscode-extension/test/vscode-stub.ts` - watchers are recorded and file events are delivered as VSCode matches them
- `vscode-extension/test/extension.test.ts` - the fake binary prints absolute directories; file events reload the sections
- `vscode-extension/README.md` - what is watched

## Work Log

### 2026-12-28T17:30:08.674Z - Worktree /home/robbiebyrd/clued-wt-0359 on fix/0359-vscode-live-refresh from origin/main (5cfac47f); baseline npm run typecheck clean, npm test 260 passed in 21 files. Step 1 written first: the fake mind-palace prints the directories each test writes (absolute by default, as the real one does since v1.2.48), and the vscode stand-in records watchers and delivers a file event only where the pattern matches the path relative to its base. Red as expected, 15 failures: no file event under an absolute directory reaches a watcher (4 tests), resolveFile names /repo/repo/docs/… (2), and 9 older tests show what else an absolute directory breaks today: Open as Text, the preview's first paint from the file, its images and checkboxes, and links between documents. The relative directories of an older binary still pass.

### 2026-12-28T17:41:46.958Z - Step 2 and the guide done in the worktree, uncommitted. `docsDir` (src/view/files.ts) resolves `dir` against the workspace folder, `resolveFile` uses it, and `watchTargets` (new src/view/watch.ts) gives each watcher its base and pattern: a directory inside the folder is `<relative dir>/**/*.md` of the folder, one outside it (or one whose name has glob characters) is its own base with `**/*.md`, the form VSCode's typings document for a folder outside the workspace. Verified: npm run typecheck clean; npm test 288 passed in 22 files (260 before), with the 9 older tests that an absolute directory broke green again; npm run package built clued-vscode-1.3.0.vsix; go test -count=1 ./plugin/ -run 'TestDocs|TestHeadingSlugs' ok. Four deliberate breaks each failed a test and were reverted (join instead of resolve, glob characters in the pattern, every watcher based on the folder, old watchers kept when the directories change). Not checked in an editor: the stand-in applies VSCode's documented rule (a pattern is matched on paths relative to its base), the real watcher has not run. Open: that manual check (moved to 0285-bbw), commit, pull request and release.

### 2026-12-28T17:46:13.801Z - Committed as 6d316564 on fix/0359-vscode-live-refresh (signed off), pushed, pull request #216 (https://github.com/robbiebyrd/clued/pull/216), together with 0360-mir. Open: the checks of the pull request, the merge, the extension's release from main, and the editor check in 0285-bbw.

### 2026-12-28T17:48:28.910Z - The checks of pull request #216 are green: check (the extension's typecheck, tests and package), dco, docs and CodeQL. Open: the merge, the extension's release from main, and the editor check in 0285-bbw.

### 2026-12-28T18:04:54.901Z - Merged: pull request #216 landed on main as 6f6690dc (checks green: check, dco, docs, CodeQL). The VSCode extension workflow on main then released clued-vscode 1.4.0 (3b45e191, tag clued-vscode-v1.4.0, GitHub release with clued-vscode-1.4.0.vsix). Complete: released in clued #216 and clued-vscode 1.4.0. The editor check stays open in 0285-bbw.
