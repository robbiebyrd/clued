---
id: 0282-j9o
title: /clued-setup offers to point the user's AGENTS.md or CLAUDE.md at the agent guide
purpose: An agent in a repository with clued installed learns how to use clued's tools without the user pasting a page by hand.
type: feat
status: pending
priority: "3"
effort: S
created: "2026-12-23T04:25:02.595Z"
updated: "2026-12-23T04:25:02.595Z"
tags:
  - docs
  - agents
  - setup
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
    - ["0040-q5c", "depends"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# /clued-setup offers to point the user's AGENTS.md or CLAUDE.md at the agent guide

## Problem Statement

Plan 0040-q5c added `docs/agents/using-clued.md`, the self-contained guide an agent in any repository reads to use clued's tools, skills, memory and plans. Nothing installs it: a user has to find the page and `@`-import or copy it into their own `AGENTS.md` or `CLAUDE.md`. The plan's Next Steps name this follow-up: `/clued-setup` offers to add a pointer (or a copy of the page) to the user's instruction file, and `/clued-uninstall` removes what setup added.

**Impact:** Without it, an agent in a user's repository does not know `find_sessions`, `remember` or the plan tools exist unless the user teaches it; the guide does the teaching only when it is in the agent's context.

## Steps

### 1: Decide the form

An `@`-import line pointing at the installed plugin's copy of the page (path depends on the plugin cache location, which the shim already knows), or a copy of the page under a marker comment; the pointer is smaller and stays current, the copy survives a plugin update that moves the file. Record the choice in the skill.

### 2: Setup

In `skills/clued-setup/SKILL.md`, after the config is written: ask the user whether to add the pointer to the repository's `AGENTS.md` (or `CLAUDE.md` when only that exists, or the user-level file when there is no repository), never without asking; append under a `<!-- clued -->` marker so uninstall can find it.

### 3: Uninstall

In `skills/clued-uninstall/SKILL.md` and `hooks/uninstall`, remove the marked block from the files setup touched; leave files without the marker alone.

### 4: Documentation

`docs/plugin.md` (what the plugin installs), `docs/agents/using-clued.md` (its opening paragraph) and `PROTOCOL.md` section 2.5 (uninstall) say what setup adds and uninstall removes.

## Acceptance Criteria

- [ ] [MANUAL] Running `/clued-setup` in a repository with an `AGENTS.md` asks before adding the pointer and adds it under a marker only on yes
- [ ] [MANUAL] Running `/clued-uninstall` removes the marked block and nothing else from that file
- [ ] VERIFY: cd mind-palace && go test -count=1 ./plugin/

## Work Log
