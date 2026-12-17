---
id: 0164-lun
title: The Sessions view and the filter on Plans and Stories
type: feat
status: complete
priority: "3"
effort: L
created: "2026-12-16T18:09:44.859Z"
updated: "2026-12-16T18:37:28.715Z"
started: "2026-12-16T18:37:23.871Z"
completed: "2026-12-16T18:37:28.715Z"
tags:
  - vscode
  - extension
  - sessions
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 4
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/src/view/sessions.ts
      - vscode-extension/src/view/provider.ts
      - vscode-extension/src/view/state.ts
      - vscode-extension/src/extension.ts
      - vscode-extension/package.json
      - vscode-extension/test/vscode-stub.ts
      - vscode-extension/test/extension.test.ts
      - vscode-extension/test/state.test.ts
  plans:
    - ["0020-bnk", "included", ["2.2"]]
    - ["0019-5fs", "included"]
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
---

# The Sessions view and the filter on Plans and Stories

## Problem Statement

The panel has no Sessions section and the trees cannot be narrowed to what one session changed.

This is section 2.2 of plan 0020-bnk, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

state: `the selected session round-trips and undefined clears it`. extension (the fake binary answers `session find` from the fixture and the stub's TreeView gains `visible` and `onDidChangeVisibility`): `the Sessions view lists All sessions first, then sessions newest first`; `selecting a session filters both trees to its documents, Archived included` (fixture documents gain `sessions`); `the trees' description is the session title, after the folder name in a multi-root workspace`; `an empty filtered tree says 'No plans changed in this session.'` (and stories); `All sessions clears the filter and the description`; `the selection survives a reload and resets to All sessions when the session is no longer listed`; `a failing session find shows its message in Sessions only and leaves the trees unfiltered`; `sessions refresh every 60 s while the view is visible and not while hidden` (fake timers); `rows count the loaded documents each session changed`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/extension.test.ts test/state.test.ts`

### 3: Implement

The Controller looks up the origin once per reset, fetches sessions alongside config and lists (a sessions failure is caught on its own and only sets the Sessions error row), then applies the filter: the stored id when it is listed, otherwise none (and the stored choice is cleared only after a successful list that lacks it). The 60 s timer runs while `views.sessions.visible` and refreshes sessions only, then re-applies counts and descriptions. View messages: the filter's empty message is set only after a successful load; loading and error messages keep precedence.

### 4: Wire package.json

views.clued gains `{ id: 'clued.sessions', name: 'Sessions' }` last; viewsWelcome for it: 'No sessions captured for this repository.'; `clued.sessions.refresh` in view/title navigation when `view == clued.sessions`; `clued.sessions.select` hidden from the palette.

### 5: Run the checks and build

`cd vscode-extension && npm run typecheck && npm test && npm run build`

### 6: Commit

`git commit -s -m "vscode-extension: a Sessions view that filters plans and stories"`

## Acceptance Criteria

- [x] Sessions view lists All sessions then sessions newest first, with state, age and document count
- [x] Selecting a session filters Plans and Stories, Archived included; All sessions clears it; the choice persists and resets when gone
- [x] A failing session find only affects the Sessions view; it refreshes every 60 s while visible
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run build

## Work Log
