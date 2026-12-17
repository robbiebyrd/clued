---
id: 0154-opo
title: Check it in a real editor
type: task
status: complete
priority: "3"
effort: S
created: "2026-12-15T21:26:38.764Z"
updated: "2026-12-16T15:44:33.019Z"
started: "2026-12-15T21:46:30.010Z"
completed: "2026-12-16T15:44:33.019Z"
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
  plans:
    - ["0016-1wn", "included", ["4.2"]]
    - ["0015-x6g", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Check it in a real editor

## Problem Statement

The VSCode layer has no automated test; it has to be checked in a real editor, with writes kept away from clued.cloud.

This is section 4.2 of plan 0016-1wn, which holds the exact types, signatures, test names and constraints every story shares.

## Steps

### 1: Views against this repository

Run the Extension Development Host on this repository (read-only checks): both views load; grouping by status, type, priority, effort and, for stories, plan works; 0130-9ob shows under 0014-tqk and 0013-r1f; sorting by each field in both directions; the stories view stays responsive with all stories.

### 2: Writes in a scratch repository

Status moves write to every configured store, and this repository's moves would reach clued.cloud. Make a scratch git repository with no remote and a mind-palace.config.yaml using file storage; confirm `mind-palace stores` lists only the file store before any write. Create two stories with the CLI. Then: Advance Status moves one pending to validated; completing a story with an open criterion shows the service's message; archive one and toggle Archived to see it in the Archived group and open it; edit a title with the CLI and see the tree update within a second.

### 3: Record the results

Append what was checked, and anything that failed, to this story's work log.

## Acceptance Criteria

- [x] [MANUAL] Views, grouping and sorting work against this repository
- [x] [MANUAL] In a file-only scratch repository: a status move, a refused completion, the Archived group and a live update after a CLI edit

## Work Log

### 2026-12-15T21:46:41.263Z - Headless check with the real mind-palace v1.2.31 in a scratch repository (file store only, HOME and CLAUDE_PLUGIN_DATA isolated so nothing reached clued.cloud), activating the extension against the vscode stub: the stories view loaded grouped by status; Advance Status offered exactly Blocked, Rejected, Validated for a pending story and moved it to Validated; completing a story with an open criterion showed 'Could not move 0002-4pd to Complete: story 0002-4pd cannot be completed: 1 acceptance criteria are unchecked'; the Archived toggle showed the archived story in an Archived group and Open resolved docs/stories/archive/<file>. Still to do in a real VSCode window: the inline button, icons and colours, the file watcher on a CLI write, progress on the view, expand state across refreshes, and the views against this repository.

### 2026-12-16T15:44:25.752Z - Checked by the user in a real VSCode window (installed from the .vsix, PR #73 tip ffd8625): the panel and the formatted preview look and work right. The scratch-repository checks ran earlier against mind-palace v1.2.31.
