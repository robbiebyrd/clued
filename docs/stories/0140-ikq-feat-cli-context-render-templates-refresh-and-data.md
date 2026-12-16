---
id: 0140-ikq
title: 'CLI: context render, templates, refresh and data'
purpose: Skills and hook scripts get context with one command.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-15T19:16:38.187Z"
updated: "2026-12-16T15:11:49.200Z"
started: "2026-12-16T15:05:59.246Z"
completed: "2026-12-16T15:11:49.200Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 11
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/cli/context_render.go
      - mind-palace/cli/context.go
      - mind-palace/cli/context_render_test.go
  stories:
    - ["0138-7jj", "depends"]
  plans:
    - ["0014-tqk", "included", ["5.1"]]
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

# CLI: context render, templates, refresh and data

## Problem Statement

Skills run several probes and format the answers themselves. One command renders a named template; three more help template authors.

This is section 5.1 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

`render git-brief` prints the text and exits 0. `--var a=b=c` sets `a` to `b=c`; `--var x` is a usage error. An unknown template prints the fallback line and exits 0, and exits 1 with `--strict`. `--strict` exits 1 when a used source is `Unavailable`, 0 when it is `Disabled`. `render` after a `git checkout` made behind its back prints the new branch. `templates` lists name, layer, description and ignored repository templates. `data` prints one JSON object keyed by field. `refresh` writes the cache file.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./cli/ -run ContextRender`

### 3: Implement

Flags as in the design's Entry points. `--session` is accepted and passed as `.Vars.session`, else `CLAUDE_SESSION_ID`: no source reads it until context records exist. `refresh` calls `Data` for the cached sources.

### 4: Run the tests and see them pass

`go test -race ./cli/`

### 5: Commit

`git commit -s -m "cli: context render, templates, refresh and data"`

## Acceptance Criteria

- [x] `context render git-brief` prints the new branch right after a checkout made outside Claude Code
- [x] It exits 0 on every failure, and 1 with `--strict` when the template or a used source is unavailable
- [x] `context templates`, `context refresh` and `context data` work as in plan 0014-tqk, 5.1
- [x] VERIFY: `cd mind-palace && go test -race ./cli/`

## Files

- `mind-palace/cli/context_render.go` - new
- `mind-palace/cli/context.go` - changed
- `mind-palace/cli/context_render_test.go` - tests

## Work Log
