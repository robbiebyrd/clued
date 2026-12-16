---
id: 0153-iv5
title: Documentation and packaging
type: chor
status: complete
priority: "3"
effort: XS
created: "2026-12-15T21:26:37.022Z"
updated: "2026-12-15T21:46:27.366Z"
started: "2026-12-15T21:46:23.355Z"
completed: "2026-12-15T21:46:27.366Z"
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
      - vscode-extension/README.md
      - README.md
      - .claude/CLAUDE.md
      - .gitignore
  plans:
    - ["0016-1wn", "included", ["4.1"]]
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
---

# Documentation and packaging

## Problem Statement

Users need to know how to install and use the extension, and the repository docs still say there is no Node code.

This is section 4.1 of plan 0016-1wn, which holds the exact types, signatures, test names and constraints every story shares.

## Steps

### 1: Write vscode-extension/README.md

What the views show; install (`cd vscode-extension && npm ci && npm run package && code --install-extension clued-vscode-*.vsix`); the settings; how the binary is found; that the Advance Status button offers only the workflow's next statuses and that the service may still refuse (open criteria); that in remote mode other people's changes appear after Refresh; untrusted workspaces show the views but cannot change status or run scripts/clued.

### 2: Update the repository docs

README.md: a short section pointing at vscode-extension/. .claude/CLAUDE.md: replace 'There is no Node code left' with a sentence naming vscode-extension/ as the only Node code, add a Layout row, and add its check (`cd vscode-extension && npm ci && npm run typecheck && npm test`) under Build and test. .gitignore: `*.vsix`.

### 3: Package

`cd vscode-extension && npm run package`

### 4: Commit

`git commit -s -m "vscode-extension: README, repository docs and packaging"`

## Acceptance Criteria

- [x] vscode-extension/README.md covers install, settings, binary lookup, status moves, remote mode and untrusted workspaces
- [x] .claude/CLAUDE.md names vscode-extension/ and its check; *.vsix is ignored
- [x] VERIFY: `cd vscode-extension && npm run package && ls clued-vscode-*.vsix`

## Files

- `vscode-extension/README.md` - new
- `README.md` - changed
- `.claude/CLAUDE.md` - changed
- `.gitignore` - changed

## Work Log
