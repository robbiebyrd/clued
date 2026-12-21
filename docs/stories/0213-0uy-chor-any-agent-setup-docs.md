---
id: 0213-0uy
title: Any-agent setup docs
purpose: A user of any MCP agent can run clued's MCP servers from one page.
type: chor
status: complete
priority: "3"
created: "2026-12-21T14:50:36.760Z"
updated: "2026-12-21T15:35:36.454Z"
started: "2026-12-21T15:32:36.646Z"
completed: "2026-12-21T15:35:36.454Z"
tags:
  - docs
  - agents
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  specs:
    - docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md
    - docs/plans/0032-z7t-impl-implement-clued-for-codex-and-other-agents.md
  plans:
    - ["0032-z7t", "included", ["2.4"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Any-agent setup docs

## Problem Statement

There is no documented way to use clued without Claude Code's plugin system.

## Steps

### 1: Write `docs/agents.md`

Binary install with checksum, MCP snippets for Codex, Cursor, Gemini CLI, VS Code/Copilot and generic stdio, each checked against the vendor's current docs (date noted).

### 2: Link from README

"Other agents" section.

## Acceptance Criteria

- [x] [MANUAL] Each snippet in `docs/agents.md` names the date its vendor format was checked
- [x] [MANUAL] README links `docs/agents.md`

## Work Log

### 2026-12-21T15:33:58.994Z - docs/agents.md written; formats for Codex, Cursor, Gemini CLI, VS Code checked via Context7 on 2026-12-21; README links it
