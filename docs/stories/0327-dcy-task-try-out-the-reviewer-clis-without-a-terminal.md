---
id: 0327-dcy
title: Try out the reviewer CLIs without a terminal
purpose: The adapters are written against what the CLIs do, not what their pages say.
type: task
status: pending
priority: "3"
effort: M
created: "2026-12-27T20:20:20.818Z"
updated: "2026-12-27T20:20:20.818Z"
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
      - mind-palace/planreview/testdata/README.md
  plans:
    - ["0069-8a8", "included", ["1.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Try out the reviewer CLIs without a terminal

## Problem Statement

The flags of Codex, Claude Code, Gemini CLI and Antigravity are known only from documentation, and one has an open report of hanging.

**Impact:** An adapter would fail, hang, run the user's hooks or be captured as a session.

## Steps

### 1: Run each CLI

On a signed-in machine, with a real plan: a good answer, no login, an unknown model.

### 2: Answer the open questions

Codex's hooks, MCP servers and rollout file; Claude Code's login and restricted mode; Claude started from inside Codex; Antigravity without a terminal.

### 3: Record

Versions, commands and redacted outputs in `planreview/testdata/`; correct plan 0043-r7l where it is wrong.

## Acceptance Criteria

- [ ] [MANUAL] `testdata/README.md` has version, command, output and exit code for each CLI, or says that it could not be tried
- [ ] [MANUAL] Each open question of plan section 1.1 has an answer there
- [ ] The fixtures hold no account, path or key

## Files

- `mind-palace/planreview/testdata/README.md`

## Work Log
