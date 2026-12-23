---
id: 0271-i33
title: Verification pass over every page, coverage closed, pull request
purpose: No page names a command, flag, key, route, tool, hook or path the code on main does not have, and every entrypoint has a documented home.
type: chor
status: pending
priority: "2"
effort: L
created: "2026-12-23T03:32:12.460Z"
updated: "2026-12-23T03:32:12.460Z"
tags:
  - docs
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  plans:
    - ["0040-q5c", "included", ["4.1", "4.2", "4.3", "4.4", "4.5", "5.1"]]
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
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# Verification pass over every page, coverage closed, pull request

## Problem Statement

The pages have never been checked against the built binary. Plan 0040-q5c phase 4 dispatches one subagent per page (or PROTOCOL.md section group) with a fixed checklist: commands run with `--help`, config keys, routes, tool names, hook names, paths and numbers checked against the source, wrong sentences fixed in place, and the commands run recorded here. Phase 5 closes the coverage matrix, runs the full repository checks and opens the pull request.

**Impact:** A page that names a command the binary no longer has sends a user or an agent down a dead path, and nothing today would catch it.

## Steps

### 1: Entry files and agent pages

Plan section 4.1: README.md, AGENTS.md, .claude/CLAUDE.md, docs/agents/working-on-clued.md, docs/agents/using-clued.md; plus the agent-rules verify scripts on AGENTS.md.

### 2: Guides moved from README

Plan section 4.2: docs/plugin.md, session-capture.md, code-sync.md, context.md, plans-and-stories.md, development.md (the last against the workflows and release scripts).

### 3: Existing guides

Plan section 4.3: docs/server.md, context-templates.md, code-graph.md, github-app.md, memory.md, other-agents.md.

### 4: Module, extension and contributor pages

Plan section 4.4: mind-palace/README.md, vscode-extension/README.md, CONTRIBUTING.md, mind-palace/codeparse/queries/README.md.

### 5: PROTOCOL.md

Plan section 4.5: sections 2-3, 4-5, 6, 7-8, 9, 10-11 at the level of names, routes, commands, keys and tool names.

### 6: Close out

Plan section 5.1: every GAP in the matrix closed, gofmt, vet, build, `go test -race ./plugin/`, `claude plugin validate . --strict`, line budgets, the pull request, the handoff note.

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./plugin/
- [ ] VERIFY: claude plugin validate . --strict
- [ ] [MANUAL] This story's work log holds, for every page and PROTOCOL.md group of plan 0040-q5c phase 4, the commands the subagent ran and each sentence it changed
- [ ] [MANUAL] The coverage matrix (story of phase 1) has no open GAP line
- [ ] [MANUAL] The pull request is open against main with the design and plan ids, the page map and the note on the extension patch release

## Work Log
