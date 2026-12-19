---
id: 0198-42x
title: Docs for peers, budget and impact
purpose: Document the three reports, their sources and limits, and the graph/impact route, and check them with real renders.
type: chor
status: in_progress
priority: "3"
created: "2026-12-19T01:08:21.821Z"
updated: "2026-12-19T03:05:07.873Z"
started: "2026-12-19T03:05:07.873Z"
tags:
  - context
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
  specs:
    - docs/plans/0028-yf9-dsgn-peers-budget-and-impact-context-reports.md
  stories:
    - ["0196-cca", "depends"]
    - ["0194-8rj", "depends"]
    - ["0197-yc9", "depends"]
    - ["0200-9ix", "depends"]
    - ["0201-l4s", "depends"]
    - ["0202-fhc", "depends"]
    - ["0203-0ga", "depends"]
    - ["0204-mk4", "depends"]
  plans:
    - ["0029-8t0", "included", ["4"]]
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

# Docs for peers, budget and impact

## Problem Statement

The three new templates and the new route need their reference documentation, so users and agents know what each field means and when a report is disabled.

## Steps

### 1: Context templates docs

In `docs/context-templates.md`, document the `peers`, `budget` and `impact` sources, their fields and their templates with example output. Cover the limits: subagent grouping relies on `agent_id`, the 30-minute window, `budget` needs `statusLine`, and `impact` needs a clued server with the graph and leaves out the callers of deleted symbols.

### 2: Graph and protocol docs

Document `graph/impact` in `docs/code-graph.md`, and check the PROTOCOL.md rows the other stories added.

### 3: Listings

List the three templates in the README, in `skills/clued-context/SKILL.md`, and in the `render_context` description and its fixture.

### 4: Real renders

After the release is out and Clued Cloud is pinned to it, render `peers`, `budget` and `impact` on this repository and record the output in the work log.

## Acceptance Criteria

- [ ] [MANUAL] `docs/context-templates.md` documents the three sources, fields, templates and limits
- [ ] [MANUAL] `docs/code-graph.md` and PROTOCOL.md describe `graph/impact`
- [ ] VERIFY: README, the clued-context skill and the `render_context` description list the three templates, and the sessionmcp fixture test passes
- [ ] [MANUAL] Real renders of the three templates against Clued Cloud are recorded in the work log
- [ ] [MANUAL] Once a release with graph/impact is on Clued Cloud, a real render of `impact` on this repository lists changed symbols and their outside callers (moved from 0197-yc9)
- [ ] [MANUAL] Once the release is on Clued Cloud: a real code_impact call on this repository returns the branch's changed symbols (moved from 0200-9ix), and a live run with two subagents editing the same file shows the peer-guard warning naming the subagent (moved from 0202-fhc)

## Files

- `docs/context-templates.md` - three sources and templates
- `docs/code-graph.md` - graph/impact
- `README.md` - template list
- `skills/clued-context/SKILL.md` - template list
- `mind-palace/session/sessionmcp/sessionmcp.go` - render_context description

## Work Log
