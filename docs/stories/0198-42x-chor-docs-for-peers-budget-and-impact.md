---
id: 0198-42x
title: Docs for peers, budget and impact
purpose: Document the three reports, their sources and limits, and the graph/impact route, and check them with real renders.
type: chor
status: complete
priority: "3"
created: "2026-12-19T01:08:21.821Z"
updated: "2026-12-21T16:39:52.378Z"
started: "2026-12-19T03:05:07.873Z"
completed: "2026-12-21T16:39:52.378Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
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

- [x] [MANUAL] `docs/context-templates.md` documents the three sources, fields, templates and limits
- [x] [MANUAL] `docs/code-graph.md` and PROTOCOL.md describe `graph/impact`
- [x] VERIFY: README, the clued-context skill and the `render_context` description list the three templates, and the sessionmcp fixture test passes
- [x] [MANUAL] Real renders of the three templates against Clued Cloud are recorded in the work log
- [x] [MANUAL] Once a release with graph/impact is on Clued Cloud, a real render of `impact` on this repository lists changed symbols and their outside callers (moved from 0197-yc9)
- [x] [MANUAL] Once the release is on Clued Cloud: a real code_impact call on this repository returns the branch's changed symbols (moved from 0200-9ix), and a live run with two subagents editing the same file shows the peer-guard warning naming the subagent (moved from 0202-fhc)

## Files

- `docs/context-templates.md` - three sources and templates
- `docs/code-graph.md` - graph/impact
- `README.md` - template list
- `skills/clued-context/SKILL.md` - template list
- `mind-palace/session/sessionmcp/sessionmcp.go` - render_context description

## Work Log

### 2026-12-19T03:19:35.876Z - Steps 1-3 done in c719477, merged at 09c1a4d. Follow-up 1b…: review-brief now marks deleted symbols, and CLAUDE.md lists peer-guard and pathmatch. The docs were corrected in these places: the SafeField character set in PROTOCOL 2.6; cache rules in 4.8 (peers and budget are never cached, impact is cached for 60 s); 7.14 names impact.go; graph routes are six, not five; date and human are added to the functions table; the clued-setup hook counts are updated. Step 4 (real renders) and the moved post-release checks wait for the release and the clued-cloud pin. The docs say 'Clued Cloud does not yet' in three places for agent_id and graph/impact; update them then.

### 2026-12-19T03:19:43.053Z - Correction: the follow-up commit is 0484935, not '1b…'.

### 2026-12-21T16:30:48.468Z - Real renders against Clued Cloud v0.2.29 (clued v1.2.43): peers listed one other live session on main with its edited file (1.5 s); budget showed context 155.7k tokens from the transcript, 7d 22% (resets Dec 22), this session ~$2.14 and today ~$41.41 (0.26 s); impact on feat/codex-open-standards (70 files changed vs origin/main) listed changed symbols with outside callers and refs, e.g. struct Config (84 outside references), struct Session, memsession UpsertSession, sessionapi Options and Handler (1.4 s). Still open: a code_impact MCP call (this session's MCP server is the installed plugin's v1.2.41, which predates code_impact) and the two-subagent peer-guard run.

### 2026-12-21T16:39:36.688Z - Live checks on 1.2.44: code_impact (through the v1.2.44 session MCP server, base ecc19b4, paths mind-palace/session/remotesession) returned status ready with the changed symbols ErrNoAgentSupport, Capabilities and the four capability tests. Two parallel subagents edited clued-wt-codex/peer-check.txt; the second got the PreToolUse warning 'clued peer-guard: peer-check.txt was edited in the last 30 minutes by another agent working in this repository: - subagent ab4bc83f (general-purpose) of this session, active 1m ago'.
