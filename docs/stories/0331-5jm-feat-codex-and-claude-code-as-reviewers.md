---
id: 0331-5jm
title: Codex and Claude Code as reviewers
purpose: A signed-in CLI reviews a design without an API key, whichever agent the user started in.
type: feat
status: pending
priority: "3"
effort: L
created: "2026-12-27T20:20:30.506Z"
updated: "2026-12-27T20:20:30.506Z"
tags:
  - plans
  - review
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/claude.go
      - mind-palace/planreview/codex.go
      - mind-palace/planreview/process.go
      - mind-palace/planreview/process_test.go
      - mind-palace/planreview/process_unix.go
      - mind-palace/planreview/process_windows.go
  stories:
    - ["0327-dcy", "depends"]
    - ["0328-4wx", "depends"]
  plans:
    - ["0069-8a8", "included", ["3.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Codex and Claude Code as reviewers

## Problem Statement

The two CLIs most users have are not reviewers yet.

**Impact:** A review would need an API key.

## Steps

### 1: Tests first

A fake executable that answers from the recorded outputs.

### 2: Process

Environment, stdin, output cap, and a timeout that ends the whole process group.

### 3: Adapters

`codex` and `claude`, with the command lines that the try-out confirmed.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview`
- [ ] VERIFY: `cd mind-palace && GOOS=windows go vet ./...`
- [ ] No child process is left after a timeout
- [ ] The child sees no key of another provider and no clued token

## Files

- `mind-palace/planreview/claude.go`
- `mind-palace/planreview/codex.go`
- `mind-palace/planreview/process.go`
- `mind-palace/planreview/process_test.go`
- `mind-palace/planreview/process_unix.go`
- `mind-palace/planreview/process_windows.go`

## Work Log
