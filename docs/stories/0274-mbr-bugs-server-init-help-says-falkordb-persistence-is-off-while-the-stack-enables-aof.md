---
id: 0274-mbr
title: server init --help says FalkorDB persistence is off while the stack enables AOF
purpose: The help of `server init` describes the FalkorDB container the stack really writes.
type: bugs
status: complete
priority: "4"
effort: XS
created: "2026-12-23T04:22:58.896Z"
updated: "2026-12-23T06:53:31.896Z"
started: "2026-12-23T06:50:33.789Z"
completed: "2026-12-23T06:53:31.896Z"
tags:
  - server
  - code-graph
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/111
progress:
  "1":
    status: complete
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# server init --help says FalkorDB persistence is off while the stack enables AOF

## Problem Statement

`mind-palace/cli/server_init.go:38` says FalkorDB runs "with no port published and persistence off", but `server/stack/stack.go:446-453` writes `REDIS_ARGS` with `--appendonly yes --appendfsync everysec` and `templates.go` mounts the `clued_falkordb_data` volume, so the graph is persisted with an append-only file. Found by the verification of `docs/code-graph.md` and `docs/server.md` (story 0271-i33); both pages now describe the AOF.

**Impact:** An operator reading the help expects the graph to vanish on restart and may plan a rebuild that is not needed, or not plan the disk the volume uses.

## Steps

### 1: Correct the help text

Say that FalkorDB publishes no port and persists its graph with an append-only file (`appendfsync everysec`) on the `clued_falkordb_data` volume; keep `PROTOCOL.md` section 9's `server init` entry in step.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && ! go run ./cmd/mind-palace server init --help | grep -q 'persistence off'
- [x] [MANUAL] The help's description of FalkorDB matches `server/stack/stack.go`'s `REDIS_ARGS` and the volume in `templates.go`

## Work Log

### 2026-12-23T06:50:36.658Z - Fixed (2026-12-23) on fix/doc-comments; the text was checked against the code it describes.

### 2026-12-23T06:53:31.403Z - Merged to main in PR #111.
