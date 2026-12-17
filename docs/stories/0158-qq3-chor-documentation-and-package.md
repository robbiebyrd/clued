---
id: 0158-qq3
title: Documentation and package
type: chor
status: complete
priority: "3"
effort: XS
created: "2026-12-16T15:17:19.252Z"
updated: "2026-12-16T15:33:45.346Z"
started: "2026-12-16T15:27:48.344Z"
completed: "2026-12-16T15:33:45.346Z"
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
      - vscode-extension/README.md
      - README.md
  plans:
    - ["0018-kzy", "included", ["2.2"]]
    - ["0017-mnl", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Documentation and package

## Problem Statement

The READMEs do not describe the preview.

This is section 2.2 of plan 0018-kzy, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Document the preview

vscode-extension/README.md: a row click opens the preview (header fields, links, one reused tab, re-render on change), Open as Text on rows, in the page and in the title bar; raw HTML is not rendered; no highlighting yet. Root README section: one sentence on the preview.

### 2: Package

`cd vscode-extension && npm run package`

### 3: Commit

`git commit -s -m "vscode-extension: document the preview"`

## Acceptance Criteria

- [x] vscode-extension/README.md and README.md describe the preview and Open as Text
- [x] VERIFY: `cd vscode-extension && npm run package`

## Files

- `vscode-extension/README.md` - changed
- `README.md` - changed

## Work Log

### 2026-12-16T15:33:43.062Z - Docs in 4e4976c and ffd8625; npm run package → clued-vscode-0.1.0.vsix, 9 files, 81 KB.
