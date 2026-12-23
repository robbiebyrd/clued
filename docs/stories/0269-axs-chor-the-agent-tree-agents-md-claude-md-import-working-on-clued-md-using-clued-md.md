---
id: 0269-axs
title: 'The agent tree: AGENTS.md, CLAUDE.md import, working-on-clued.md, using-clued.md'
purpose: An agent working on the repository reads only what that work needs; an agent using clued as a tool has one self-contained page.
type: chor
status: complete
priority: "2"
effort: L
created: "2026-12-23T03:31:47.927Z"
updated: "2026-12-23T04:28:09.775Z"
started: "2026-12-23T03:59:56.025Z"
completed: "2026-12-23T04:22:21.546Z"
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
    pull_request: https://github.com/robbiebyrd/clued/pull/102
  plans:
    - ["0040-q5c", "included", ["2.1", "2.2", "2.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# The agent tree: AGENTS.md, CLAUDE.md import, working-on-clued.md, using-clued.md

## Problem Statement

`.claude/CLAUDE.md` is the only agent instruction file, Claude Code reads it alone, Codex and other agents get nothing, and 70 of its 255 lines duplicate the package map in `mind-palace/README.md`. No page tells an agent in any repository how to use clued's tools, skills, memory and plans. Design 0039-u8z splits this into a root `AGENTS.md` (working on the repository only, under 150 lines), `.claude/CLAUDE.md` as `@../AGENTS.md` plus Claude-only notes, and two pages under `docs/agents/`.

**Impact:** Every session on this repository loads the agent file twice (natively and through the prime report); text that does not belong there costs context in every session.

## Steps

### 1: AGENTS.md and .claude/CLAUDE.md

Plan 0040-q5c section 2.1: `TestDocsAgentsFile` (150-line cap, no session tool names, `@../AGENTS.md` first, no root CLAUDE.md), then `AGENTS.md` with Build and test, Rules and Map, then `.claude/CLAUDE.md` reduced.

### 2: working-on-clued.md and one package map

Plan section 2.2: the repository-level layout rows and every convention of the old CLAUDE.md, each convention under its own heading; the `mind-palace/` rows merged into `mind-palace/README.md#layout`.

### 3: using-clued.md

Plan section 2.3: `TestDocsUsingCluedCoversToolsAndSkills`, then the self-contained tool and skill guide with a Mode column (local-only tools, `search_semantic` needs an embedder).

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'
- [x] VERIFY: test $(wc -l < AGENTS.md) -le 150 && test $(wc -l < .claude/CLAUDE.md) -le 30 && awk 'NR<=60' AGENTS.md | grep -q '^## Map'
- [x] VERIFY: cd mind-palace && go test ./plugin/ -run 'TestPluginValidateStrict|TestDocsAgentsFile'
- [x] [MANUAL] Every convention bullet of the old `.claude/CLAUDE.md` (git show main:.claude/CLAUDE.md) has a heading in `docs/agents/working-on-clued.md`, and no `mind-palace/` package is described in two tables

## Work Log
