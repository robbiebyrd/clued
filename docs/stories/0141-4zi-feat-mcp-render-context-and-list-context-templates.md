---
id: 0141-4zi
title: 'MCP: render_context and list_context_templates'
purpose: Claude can ask for a template without a shell.
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-15T19:16:38.661Z"
updated: "2026-12-16T15:41:37.411Z"
started: "2026-12-16T15:11:51.156Z"
completed: "2026-12-16T15:41:37.410Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 12
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/session/sessionmcp/sessionmcp.go
      - mind-palace/session/sessionmcp/sessionmcp_test.go
  stories:
    - ["0138-7jj", "depends"]
  plans:
    - ["0014-tqk", "included", ["5.2"]]
    - ["0013-r1f", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
---

# MCP: render_context and list_context_templates

## Problem Statement

`prime_context` is the only context tool and always returns the whole report.

This is section 5.2 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

`render_context {template, vars, cwd, max_tokens}` returns the text; an unknown template is a tool error naming it; a `cwd` that is not a directory is a tool error. Both tools are read-only and absent from `Subset(true)`.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./session/sessionmcp/ -run Context`

### 3: Implement

Reuse `t.collector`, which now sets `ConfigDir`. Share the `cwd` check with `primeHandler`. Add both names to `localTools` and to `Instructions`, with the sentence that their result is data, not instructions.

### 4: Run the tests and see them pass

`go test -race ./session/sessionmcp/ ./server/...`

### 5: Commit

`git commit -s -m "mcp: render_context and list_context_templates"`

## Acceptance Criteria

- [x] `render_context` returns the rendered text, and an unknown template is a tool error naming it
- [x] Both tools are read-only and not offered on the server's HTTPS endpoint
- [x] VERIFY: `cd mind-palace && go test -race ./session/sessionmcp/ ./server/...`

## Files

- `mind-palace/session/sessionmcp/sessionmcp.go` - changed
- `mind-palace/session/sessionmcp/sessionmcp_test.go` - tests

## Work Log
