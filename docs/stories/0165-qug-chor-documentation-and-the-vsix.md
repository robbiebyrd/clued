---
id: 0165-qug
title: Documentation and the vsix
type: chor
status: in_progress
priority: "3"
effort: XS
created: "2026-12-16T18:09:46.138Z"
updated: "2026-12-17T20:28:20.882Z"
started: "2026-12-16T18:37:29.892Z"
tags:
  - vscode
  - extension
  - sessions
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 5
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/README.md
      - README.md
      - .claude/CLAUDE.md
  plans:
    - ["0020-bnk", "included", ["3.1"]]
    - ["0019-5fs", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
---

# Documentation and the vsix

## Problem Statement

Users need to know what the Sessions view shows and why older sessions filter to nothing.

This is section 3.1 of plan 0020-bnk, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Document

vscode-extension/README.md: the Sessions view (what is listed, selecting, All sessions, refresh, errors, that only writes from this release on are credited, that VSCode's own status moves are not credited) and `session find` in how it gets its data. Root README: one sentence. .claude/CLAUDE.md vscode-extension row: `session find` among the CLI calls.

### 2: Package

`cd vscode-extension && npm run package`

### 3: Commit

`git commit -s -m "vscode-extension: document the Sessions view"`

## Acceptance Criteria

- [x] The extension README and root README describe the Sessions view
- [ ] [MANUAL] In a real window, a session's writes show under it after this release
- [x] VERIFY: cd vscode-extension && npm run package

## Work Log

### 2026-12-16T20:37:07.775Z - Installed the rebuilt vsix in a real window: the Sessions section shows and looks right (user). Stamped writes can only show under a session once this release is out; that check stays open.
