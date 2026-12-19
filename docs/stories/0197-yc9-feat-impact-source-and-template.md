---
id: 0197-yc9
title: impact source and template
purpose: Render the branch's changed symbols with their callers outside the changed files, from one graph/impact call.
type: feat
status: in_progress
priority: "3"
created: "2026-12-19T01:08:07.006Z"
updated: "2026-12-19T02:10:18.672Z"
started: "2026-12-19T02:10:18.672Z"
tags:
  - context
  - impact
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
  specs:
    - docs/plans/0028-yf9-dsgn-peers-budget-and-impact-context-reports.md
  stories:
    - ["0195-usc", "depends"]
    - ["0194-8rj", "depends"]
  plans:
    - ["0029-8t0", "included", ["3.2"]]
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
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# impact source and template

## Problem Statement

With `graph/impact` (0195-usc) on the server, the collector still needs the changed line ranges of the working tree against the merge base. It also needs a source that calls the route with the session's view and handles local mode, a server without the graph, and an unknown session. And it needs the template.

## Steps

### 1: DiffRanges

Write failing gitprobe tests from plan 0029-8t0 section 3.2, step 1. Then implement `DiffRanges`: `diff -U0 --no-color --no-ext-diff -M -z <merge-base>`, with the hunk headers parsed into new-file ranges. It keeps code and document files only, at most 100.

### 2: Source

Add `ctxdata.Impact`, the `ctxsource.ImpactSource` port, `Deps.Graph` and the `impact` source (60-second max age with the git fingerprint). The view is `{Deps.SessionID(), current branch}`, retried with the ref alone on `ErrUnknownSession`. Disabled and unavailable cases go through a new `graphSentinel`. Add `rootTypes`.

### 3: Template

Add `builtin/impact.tmpl` (maxChars 3000) as in plan 0028-yf9, with goldens for items, none and disabled. Update the loader's built-in list.

### 4: Wire and run

Set `Deps.Graph` in remote mode in `cli/context.go` and `sessionmcp` with `remotecode.New(client, slug)`. Run `go test -race ./collect/... ./cli/ ./session/sessionmcp/`.

## Acceptance Criteria

- [ ] VERIFY: `DiffRanges` reports added and deleted ranges, renames by new path, deleted files, paths with spaces and uncommitted edits, skips binaries and caps at 100 files
- [ ] VERIFY: `impact` is disabled in local mode and on a server without the graph, retries an unknown session with the ref, and is unavailable when the server cannot be reached
- [ ] VERIFY: `impact.tmpl` goldens pass; the loader lists `impact`
- [ ] [MANUAL] A real render of `impact` on this repository against Clued Cloud lists changed symbols and outside callers
- [ ] VERIFY: `go test -race ./...` passes

## Files

- `mind-palace/collect/gitprobe/gitprobe.go` - DiffRanges
- `mind-palace/collect/ctxsource/impact.go` - new: impact source
- `mind-palace/collect/ctxtmpl/builtin/impact.tmpl` - new template
- `mind-palace/collect/ctxdata/ctxdata.go` - Impact, FileRanges
- `mind-palace/cli/context.go` - Deps.Graph wiring
- `mind-palace/session/sessionmcp/sessionmcp.go` - Deps.Graph wiring

## Work Log
