---
id: 0159-5bq
title: 'Preview: load images and fix the review''s minor findings'
type: impr
status: complete
priority: "3"
effort: M
created: "2026-12-16T15:45:24.241Z"
updated: "2026-12-16T15:48:55.751Z"
started: "2026-12-16T15:45:29.238Z"
completed: "2026-12-16T15:48:55.751Z"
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
  "5":
    status: pending
  "6":
    status: pending
  "7":
    status: pending
  "8":
    status: pending
---

# Preview: load images and fix the review's minor findings

## Problem Statement

The final review of the preview (plan 0018-kzy) left seven minor findings, and images in a document did not load because the page's CSP had no img-src. The user asked for both: fix the findings and load images when a document has them.

## Steps

### 1: Images in a document load

Test first, then the change.

### 2: A slow or failing preview load never delays or fails the tre

Test first, then the change.

### 3: A clued

Test first, then the change.

### 4: Table column alignment survives the CSP

Test first, then the change.

### 5: A deleted document says it no longer exists and offers no Op

Test first, then the change.

### 6: Failures to open a link or a file are reported, and Open as 

Test first, then the change.

### 7: Links and images through a symlink that leaves the workspace

Test first, then the change.

### 8: A row click keeps focus in the tree

Test first, then the change.

## Acceptance Criteria

- [x] Images in a document load: workspace files through the webview, https and data: images directly; anything outside the workspace is shown as its alt text
- [x] A slow or failing preview load never delays or fails the trees' reload
- [x] A clued:doc link to an id the panel does not know, or one shaped like a flag, does nothing
- [x] Table column alignment survives the CSP
- [x] A deleted document says it no longer exists and offers no Open as Text
- [x] Failures to open a link or a file are reported, and Open as Text without a file says so
- [x] Links and images through a symlink that leaves the workspace are ignored
- [x] A row click keeps focus in the tree
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Work Log

### 2026-12-16T15:48:54.009Z - Done in 7fcd779 on feat/vscode-extension (PR #73): 17 new tests watched failing first, then typecheck clean, vitest 137/137, build and package ok (82 KB vsix).
