---
id: 0314-0kg
title: The get_limits tool says that it covers Codex
purpose: Its description names only the status line of Claude Code.
type: impr
status: complete
priority: "4"
created: "2026-12-26T10:00:09.946Z"
updated: "2026-12-26T16:03:22.772Z"
started: "2026-12-26T10:00:12.480Z"
completed: "2026-12-26T16:03:21.607Z"
tags:
  - codex
  - mcp
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 183: https://github.com/robbiebyrd/clued/pull/183
progress:
  "1":
    status: complete
---

# The get_limits tool says that it covers Codex

## Problem Statement

The description of the MCP tool `get_limits` says that the samples come from the status line of Claude Code. Since Codex sessions are captured it also returns the limits from their files. The help of `session limits` and two comments say the same.

**Impact:** An agent that is asked about the limits of Codex may not call the tool, or may take a sample of Codex for one of Claude Code.

## Steps

### 1: The text

Name both sources in the description, in the two tests that hold it, in the help of `session limits` and in the comments. The text budget of the tools must hold.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -count=1 ./session/sessionmcp ./plugin`: the description names both sources, and TestCodexPluginToolBudget passes
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T10:00:14.799Z - 2026-12-26: checked against the current code before it was written down, and started on a branch of its own.

### 2026-12-26T16:03:22.772Z - 2026-12-26: merged (PR 183). The tool texts take 56,107 of 57,500 bytes.
