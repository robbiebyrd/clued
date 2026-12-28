---
id: 0360-mir
title: The VSCode Plans and Stories sections read the documents again every minute while they are visible
purpose: 'Keep the sections current when no file event arrives: a change on the server of a shared project, a file event the system did not deliver, or a first load that failed.'
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-28T17:23:40.965Z"
updated: "2026-12-28T18:04:59.481Z"
started: "2026-12-28T17:33:45.783Z"
completed: "2026-12-28T18:04:59.481Z"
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
  "5":
    status: complete
---

# The VSCode Plans and Stories sections read the documents again every minute while they are visible

## Problem Statement

The Plans and Stories sections refresh on file events only. Where the files are not the primary store (a project a Clued Cloud workspace shares, where the server is), a change another member makes reaches no file, and the extension's README says it shows after a press on Refresh. A file event the system does not deliver (a watch limit, a network file system) leaves the sections stale the same way, and the watchers are only set up after a load that succeeded, so a first load that failed is never tried again by itself.

Only the Sessions section has a timer (every 60 s while it is visible).

**Impact:** A section a person is looking at can show old statuses for as long as nobody presses Refresh, and the file watcher regression of 2026-12-22 went unnoticed for six days because nothing else kept the sections current.

## Steps

### 1: A background request of the Refresher

`Refresher.request(true)` asks for a run nobody is waiting for; a run is a background run only when every request it answers was one, and `busy` says whether a run is scheduled or running.

### 2: The timer

While the Plans or the Stories section is visible the documents are read again every 60 s, and once when a section becomes visible. This read shows no progress bar, lists no sessions (the Sessions section keeps its own timer) and is skipped while another load is scheduled or running.

### 3: A read that finds nothing new redraws nothing

`DocTreeProvider.setData` fires its change event only when the documents, the configuration or the plan titles differ from what it holds.

### 4: Guides

The extension's README: the sections also refresh every minute while visible, so a change on the server shows without Refresh.

### 5: Release

Commit signed off, pull request, and the extension's release from main.

## Acceptance Criteria

- [x] While the Plans or the Stories section is visible, `plan list` and `story list` run again every 60 s; with both hidden they do not.
- [x] A section that becomes visible reads the documents again at once.
- [x] The timer's read shows no progress in the sections and runs no `session find`; the Sessions section's own timer is unchanged.
- [x] The timer does not start a read while one is scheduled or running, and a press on Refresh during the timer's wait still shows progress.
- [x] A read that returns the same documents fires no tree change event; one that returns a changed document does.
- [x] A load that failed is tried again by the timer and the sections recover without a press on Refresh.
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run package

## Files

- `vscode-extension/src/view/refresher.ts` - background requests and `busy`
- `vscode-extension/src/view/provider.ts` - `setData` fires only on a change
- `vscode-extension/src/extension.ts` - the documents' timer and the background load
- `vscode-extension/test/refresher.test.ts` - background requests
- `vscode-extension/test/extension.test.ts` - the timer, the visibility and the unchanged read
- `vscode-extension/README.md` - the refresh paragraph

## Work Log

### 2026-12-28T17:41:47.327Z - Steps 1 to 4 written test-first in the worktree /home/robbiebyrd/clued-wt-0359 (branch fix/0359-vscode-live-refresh), uncommitted. `Refresher.request(true)` is a background request and `busy` says a run is scheduled or running; the Controller reads the documents again every 60 s (`DOCS_REFRESH_MS`) while Plans or Stories is visible and once when one comes into view, without progress and without `session find`, and not while a load is on its way; `DocTreeProvider.setData` fires only when the documents, the configuration or the plan titles changed. Verified: npm run typecheck clean; npm test 288 passed in 22 files; npm run package built. Seven deliberate breaks each failed a test and were reverted (the timer ignoring a load on its way, every run a background run, the last request deciding the kind of run, dispose leaving the interval, a background load listing sessions, no read when a section shows, setData always firing). My calls, for Robbie to change: no setting for the interval or to turn it off (as the Sessions timer has none), and a background read that fails shows the error row like any other load, replaced by the tree on the next read that succeeds. Open: the manual check (moved to 0285-bbw), commit, pull request and release.

### 2026-12-28T17:46:14.130Z - Committed as 6d316564 on fix/0359-vscode-live-refresh (signed off), pushed, pull request #216 (https://github.com/robbiebyrd/clued/pull/216), together with 0359-exk. The commit is feat, so the extension's next release is 1.4.0. Open: the checks of the pull request, the merge, the extension's release from main, and the editor check in 0285-bbw.

### 2026-12-28T17:48:29.448Z - The checks of pull request #216 are green: check (the extension's typecheck, tests and package), dco, docs and CodeQL. Open: the merge, the extension's release from main, and the editor check in 0285-bbw.

### 2026-12-28T18:04:55.343Z - Merged: pull request #216 landed on main as 6f6690dc (checks green: check, dco, docs, CodeQL). The VSCode extension workflow on main then released clued-vscode 1.4.0 (3b45e191, tag clued-vscode-v1.4.0, GitHub release with clued-vscode-1.4.0.vsix). Complete: released in clued #216 and clued-vscode 1.4.0. The editor check stays open in 0285-bbw.
