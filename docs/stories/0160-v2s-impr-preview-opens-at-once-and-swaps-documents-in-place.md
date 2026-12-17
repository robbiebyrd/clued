---
id: 0160-v2s
title: Preview opens at once and swaps documents in place
type: impr
status: complete
priority: "3"
effort: S
created: "2026-12-16T16:12:21.636Z"
updated: "2026-12-16T16:12:29.994Z"
started: "2026-12-16T16:12:25.055Z"
completed: "2026-12-16T16:12:29.994Z"
tags:
  - vscode
  - extension
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 2
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
  plans:
    - ["0018-kzy", "included"]
    - ["0017-mnl", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
---

# Preview opens at once and swaps documents in place

## Problem Statement

Opening a plan or story, and switching documents in an open preview, waited for `mind-palace get` (about 0.36 s here) on a blank page, then reloaded the whole webview.

## Steps

### 1: A row click paints the tab at once from the listed front mat

Test first, then the change.

### 2: The store's version from mind-palace get replaces it only wh

Test first, then the change.

### 3: A document without a local file shows its header and a loadi

Test first, then the change.

### 4: Moving to another document in an open tab swaps the page con

Test first, then the change.

## Acceptance Criteria

- [x] A row click paints the tab at once from the listed front matter and the file on disk
- [x] The store's version from mind-palace get replaces it only when it differs
- [x] A document without a local file shows its header and a loading line until get answers
- [x] Moving to another document in an open tab swaps the page content without reloading the webview
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Work Log

### 2026-12-16T16:12:28.735Z - Done in 9ab8538 on feat/vscode-extension (PR #73): typecheck clean, vitest 147/147, build and package ok.
