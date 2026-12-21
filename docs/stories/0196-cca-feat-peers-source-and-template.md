---
id: 0196-cca
title: peers source and template
purpose: Render which other agents work in this repository now, with their files and the ones that overlap this worktree's.
type: feat
status: complete
priority: "3"
created: "2026-12-19T01:08:06.673Z"
updated: "2026-12-19T02:26:45.486Z"
started: "2026-12-19T02:10:16.515Z"
completed: "2026-12-19T02:26:45.486Z"
tags:
  - context
  - peers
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
    - ["0193-qlr", "depends"]
    - ["0194-8rj", "depends"]
  plans:
    - ["0029-8t0", "included", ["1.2"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# peers source and template

## Problem Statement

`Service.Peers` (0193-qlr) finds the live agents. The collector needs a source that gives the template those agents with their overlap: a peer's file that this agent edited, or that `git status` reports changed here. It also needs the template itself.

## Steps

### 1: Overlap

Write failing tests for `overlap(peerFiles, selfFiles, changed []string) []string`. The match is a path-segment suffix match: `a/b.go` matches `x/a/b.go`, and `b.go` does not match `ab.go`. Then implement it.

### 2: Source

Add `ctxdata.Peers`, the `ctxsource.PeerSource` port, the `sessionsource.Peers` adapter, and the `peers` source (`Always`). A nil `Deps.Peers` disables it with `store disabled`, a store error makes it unavailable, and with no current session `SelfUnknown` is set. Add `rootTypes`.

### 3: Template

Add `builtin/peers.tmpl` (maxChars 2000) as in plan 0028-yf9, with goldens for peers present, none and disabled. Update the loader's built-in list.

### 4: Wire and run

Wire it in `cli/context.go` and `sessionmcp` (`c.Peers = src`). Run `go test -race ./collect/... ./cli/ ./session/sessionmcp/`.

## Acceptance Criteria

- [x] VERIFY: `overlap` pairs repository-relative paths by path-segment suffix and takes both Self's edits and `git status` changes
- [x] VERIFY: `peers` is disabled with a nil port, unavailable on a store error, and marks an unknown current session
- [x] VERIFY: `peers.tmpl` goldens pass for peers, none and disabled; the loader lists `peers`
- [~] [MANUAL] A real render of `peers` in this repository, while a subagent edits in a worktree, lists that subagent with its files
- [x] VERIFY: `go test -race ./...` passes

## Files

- `mind-palace/collect/ctxsource/peers.go` - new: peers source and overlap
- `mind-palace/collect/ctxtmpl/builtin/peers.tmpl` - new template
- `mind-palace/collect/ctxdata/ctxdata.go` - Peers
- `mind-palace/collect/sources/sessionsource/sessionsource.go` - Peers adapter
- `mind-palace/cli/context.go` - wiring
- `mind-palace/session/sessionmcp/sessionmcp.go` - wiring

## Work Log

### 2026-12-19T02:26:20.320Z - Done in e16898b, merged into feat/peers-budget-impact. Deviations: the port returns ctxsource.PeerSet{Self, Items, SelfFiles} so the source knows whether the current session was found; prime.go gains Collector.Peers; Peer.Dir shows the cwd with ~; Host is blank on this machine; a git status failure is ignored; at most 5 files are listed, then (+N). Criterion 4 (a real render that lists a subagent separately) waits for a release: Clued Cloud runs v1.2.41, whose FileEvents projection does not return agent_id (added by 0193 on this branch), so subagent edits show under the main thread there.

### 2026-12-19T02:26:43.828Z - Criterion 4 is moved to 0199-iez: it needs a release and a clued-cloud pin first. 0199 already waits for both.
