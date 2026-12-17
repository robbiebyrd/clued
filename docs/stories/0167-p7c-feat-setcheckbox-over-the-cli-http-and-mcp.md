---
id: 0167-p7c
title: setCheckbox over the CLI, HTTP and MCP
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-17T15:03:37.214Z"
updated: "2026-12-17T15:37:58.044Z"
started: "2026-12-17T15:37:47.037Z"
completed: "2026-12-17T15:37:58.044Z"
tags:
  - mind-palace
  - checkboxes
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 2
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/ops/documents.go
      - mind-palace/ops/ops.go
      - mind-palace/cli/cli.go
      - PROTOCOL.md
      - mind-palace/README.md
      - mind-palace/cli/checkboxes_test.go
  plans:
    - ["0022-z40", "included", ["1.2"]]
    - ["0021-2yf", "included"]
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
---

# setCheckbox over the CLI, HTTP and MCP

## Problem Statement

The new operation needs to reach the CLI the extension runs, and the MCP tools agents use.

This is section 1.2 of plan 0022-z40, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

cli/checkboxes_test.go: `TestCLISetCheckbox` (create a plan from create-impl.json, `plan set-checkbox <id> 1 --text=<its text>` ticks it in the file; `set-checkbox <id> 1 open` unticks; a wrong `--text` exits 9 with kind Conflict; index 99 exits 16 with UnknownCheckbox); `TestMCPSetCheckbox` (stdio `mcp`: `story_setCheckbox` on a created story's first criterion ticks it).

### 2: Run them and see them fail

`cd mind-palace && go test ./cli/ -run SetCheckbox`

### 3: Implement and document

Register next to the content operations; the CLI command lives with the kind commands. PROTOCOL.md: the operation, its parameters, the guard, the UnknownCheckbox row (400, 16) and the CLI line. mind-palace/README.md: one line where criteria are described.

### 4: Run the module's checks

`cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 5: Commit

`git commit -s -m "mind-palace: set-checkbox in the CLI, HTTP and MCP"`

## Acceptance Criteria

- [x] plan|story set-checkbox works with --text and a state
- [x] plan_setCheckbox and story_setCheckbox exist
- [x] PROTOCOL.md documents the operation and UnknownCheckbox
- [x] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...

## Work Log
