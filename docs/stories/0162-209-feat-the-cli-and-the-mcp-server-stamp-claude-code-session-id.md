---
id: 0162-209
title: The CLI and the MCP server stamp CLAUDE_CODE_SESSION_ID
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-16T18:09:43.842Z"
updated: "2026-12-16T18:37:16.346Z"
started: "2026-12-16T18:37:10.238Z"
completed: "2026-12-16T18:37:16.346Z"
tags:
  - mind-palace
  - sessions
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 2
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/clientcfg/clientcfg.go
      - mind-palace/cli/palace.go
      - PROTOCOL.md
      - mind-palace/README.md
      - mind-palace/cli/sessions_test.go
  plans:
    - ["0020-bnk", "included", ["1.2"]]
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

# The CLI and the MCP server stamp CLAUDE_CODE_SESSION_ID

## Problem Statement

The service can stamp a session, but nothing gives it one: the CLI and the MCP server must read CLAUDE_CODE_SESSION_ID.

This is section 1.2 of plan 0020-bnk, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

cli/sessions_test.go: `TestCLIStampsSessionFromEnv` (t.Setenv CLAUDE_CODE_SESSION_ID to a UUID, no remote config; `plan create` then `plan set-status` give a file whose front matter lists the id once); `TestCLIWithoutSessionEnv` (the variable unset: no `sessions:` line); `TestMCPStampsSessionFromEnv` (the stdio `mcp` command started with the variable set; `story_create` through the client stores the id). Reuse the helpers of cli_test.go (`exec`, `startStdioCommand`).

### 2: Run them and see them fail

`cd mind-palace && go test ./cli/ -run 'Session'`

### 3: Implement

Options field and the env read; nothing else reads the variable.

### 4: Document

PROTOCOL.md: the `sessions` field in the front matter reference (managed, stamped from CLAUDE_CODE_SESSION_ID by the CLI and the MCP server, never by the HTTP server or the GitHub sync, rejected by patch). mind-palace/README.md: one row or sentence where the managed fields are listed.

### 5: Run the module's checks

`cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 6: Commit

`git commit -s -m "mind-palace: the CLI and the MCP server credit writes to CLAUDE_CODE_SESSION_ID"`

## Acceptance Criteria

- [x] CLI commands and the MCP tools stamp the id from CLAUDE_CODE_SESSION_ID
- [x] Without the variable nothing is stamped
- [x] PROTOCOL.md documents the field
- [x] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...

## Work Log
