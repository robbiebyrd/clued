---
id: 0394-w3t
title: Commands and MCP servers apply the settings of their repository
purpose: A client that runs only commands or MCP servers gets the settings too, and renews its copy.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:50:50.116Z"
updated: "2027-01-01T04:50:50.116Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 8
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/session.go
      - mind-palace/cli/main_test.go
      - mind-palace/cli/session_repo_config_test.go
      - mind-palace/session/sessionmcp/sessionmcp.go
      - mind-palace/session/sessionmcp/sessionmcp_test.go
  stories:
    - ["0393-cfu", "depends"]
  plans:
    - ["0072-bp4", "included", ["3.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
---

# Commands and MCP servers apply the settings of their repository

## Problem Statement

Only hooks would apply and renew a copy. An agent without hooks runs clued's commands and MCP servers, and a server that runs for days has to notice a copy that changed.

**Impact:** Users of Cursor, Gemini CLI and Copilot would never get a workspace's tightening values.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 3.3, Step 1.

### 2: Implement

`sessionConfig` of the working directory outside a hook, `startRepoRefresh` with its limits, the copy read again when its file changed, and `sessionmcp.Tools.Current`.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./cli/ ./session/sessionmcp/`
- [ ] VERIFY: `cd mind-palace && go test -race ./...`
- [ ] A command applies the copy of its working directory
- [ ] A stale copy starts one detached refresh in 10 minutes for a process, and none in a hook, in the refresh itself or in local mode
- [ ] No test starts the test binary: `TestMain` replaces `startRepoRefresh`
- [ ] A running process reads a changed copy again

## Files

- `mind-palace/cli/session.go`
- `mind-palace/cli/main_test.go`
- `mind-palace/cli/session_repo_config_test.go`
- `mind-palace/session/sessionmcp/sessionmcp.go`
- `mind-palace/session/sessionmcp/sessionmcp_test.go`

## Work Log
