---
id: 0217-mo2
title: Codex adapter for neutral transcript records
purpose: Each line of a Codex rollout becomes the neutral record clued's readers will use, with the original line left as it is.
type: feat
status: in_progress
priority: "3"
created: "2026-12-21T14:50:42.925Z"
updated: "2026-12-23T14:46:58.741Z"
started: "2026-12-23T10:41:20.130Z"
tags:
  - codex
  - capture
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
  web:
    'Pull request #125': https://github.com/robbiebyrd/clued/pull/125
  plans:
    - ["0033-tlp", "included", ["4.1"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: in_progress
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex adapter for neutral transcript records

## Problem Statement

clued's transcript readers understand only Claude Code's line shape. Design 0041-he5 replaces the translation this story first described: the original Codex line stays as it is, and an adapter turns it into the neutral record that 0291-y6w defines. This story is that adapter. No reader uses it yet, and nothing captures Codex sessions yet.

## Steps

### 1: The adapter

Every row of the design's Codex mapping, its table of tool names and its rules for argv commands, ids, refusals and older versions, beside `LimitsInput` in `session/agents/codex`. It keeps no state between lines.

### 2: Goldens and checks

Golden records for the eleven recorded rollouts, read by hand. ATIF's schemas, damaged and unknown lines, no conversation text twice, injected text never shown as the user's, usage equal to Codex's own totals.

### 3: More recordings

Visible reasoning, an image, an API error, a long-running script, a successful MCP call, a reverted thread and a legacy-mode session, once the owner allows recording them (open question 5 of the design). Until then those rules follow Codex's source.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/agents/... ./session/agentline/...`
- [x] VERIFY: every row of the design's Codex mapping is covered by a test on a recorded line, or on a synthetic one made after Codex's source
- [x] VERIFY: the usage of each recorded thread equals Codex's own total
- [x] [MANUAL] The goldens were read by hand and agree with the design's mapping tables
- [ ] [MANUAL] The rules that follow only Codex's source are checked against recordings
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:54.368Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.

### 2026-12-23T10:41:21.880Z - Rewritten and started (2026-12-23) as design 0041-he5 describes it, before the design is approved: no open question changes the code, only step 3 needs the owner's yes. Its branch builds on 0291-y6w and stays a draft until the approval.

### 2026-12-23T12:18:59.882Z - Built and reviewed (2026-12-23), in draft pull request #125 on top of #124. Three reviews gave ten important and eleven minor findings; the important ones are fixed and a fourth review confirmed it. The goldens were read by agents: by the one that wrote the adapter, and in part by a reviewer. Whole suite passes with the race detector, without MongoDB. Each row of the mapping was compared with the recorded and synthetic lines: all are covered. Step 3 and its criterion wait for the recordings.

### 2026-12-23T12:19:01.117Z - For the stories that move readers: join a call, its output and its item by action id and count errors by id. The status running is no outcome, but an exit code on any line of the action overrules it. A system step with an error comes before the turn_duration_ms case, because a failed turn gives both. The error flag must read Step.CheckedTexts, or the instructions of every session are flagged. A digest joins a subagent's answer to its spawn by the step's author.

### 2026-12-23T14:46:58.478Z - PR #125 merged on 2026-12-23, after the design was approved. The owner allowed more recordings; step 3 has started.
