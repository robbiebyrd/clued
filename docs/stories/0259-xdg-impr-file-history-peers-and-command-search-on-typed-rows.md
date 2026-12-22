---
id: 0259-xdg
title: File history, peers and command search on typed rows
purpose: Serve file_history, peers and search_commands for both agents from the typed rows.
type: impr
status: complete
priority: "2"
effort: M
created: "2026-12-22T16:27:51.396Z"
updated: "2026-12-22T22:27:57.923Z"
started: "2026-12-22T22:22:30.943Z"
completed: "2026-12-22T22:27:57.923Z"
tags:
  - hooks
  - agenthook
  - codex
  - p2-wave-7
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 25
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0257-tub", "depends"]
    - ["0258-guj", "depends"]
    - ["0220-52i", "included"]
  plans:
    - ["0038-vw4", "included", ["3.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# File history, peers and command search on typed rows

## Problem Statement

`query.Files`, `query.Peers`, `SearchCommands` and `topCommands` read Claude Code fields and the old enrichments from raw documents.

The full task, with interfaces, test names and exact values, is section 3.3 of plan 0038-vw4; design 0036-how gives the reasons.

## Steps

### 1: Update the tests

Existing expectations kept except the `glob`/`ls` operation keys (now `list`); add `TestFileHistoryCodexPatchPerFile`, `TestPeersSeeCodexEdits`, `TestSearchCommandsFindsCodexShell`.

### 2: Implement on rows

`FileHistory`, `Peers` (`write`, `edit`, `delete`, `move` count), `SearchCommands`, `topCommands`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./session/query/ ./session/sessionmcp/`

## Work Log

### 2026-12-22T22:27:56.621Z - Task 3.3 implemented 9ba3e37 (peers count write/edit/delete/move rows, docs name the v2 enrichers, three Codex tests), reviewed clean (3 Minor deferred); merged into the readers trunk as 03c8102. Criterion ran on 03c8102: query, sessionmcp ok.
