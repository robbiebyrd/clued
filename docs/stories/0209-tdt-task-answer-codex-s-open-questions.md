---
id: 0209-tdt
title: Answer Codex's open questions
purpose: Fix the Codex facts the design depends on before any product code uses them.
type: task
status: ready
priority: "3"
created: "2026-12-21T14:50:32.187Z"
updated: "2026-12-21T16:21:06.614Z"
tags:
  - codex
  - spike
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
  plans:
    - ["0033-tlp", "included", ["1.2", "1.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Answer Codex's open questions

## Problem Statement

Plan 0030-nrn rests on facts the docs do not give: what Codex's hook trust hash covers, the rollout layout and record types, subagent transcript location, whether one session spans several rollout files, what `codex resume` needs, and what Codex sets in hook and MCP environments (`CLAUDE_PLUGIN_DATA`). A wrong guess on the trust hash would silently stop capture after every release.

## Steps

### 1: Trust hash

Edit a hook entry four ways (command, timeout, matcher, the file behind an unchanged command) and record which make Codex skip it until `/hooks` review.

### 2: Rollout, resume and environment facts

Per plan 0032-z7t section 1.2 steps 2-4, recorded in the testdata README.

### 3: Record on the design plan

Tick 0030-nrn's open questions and add the answers to its Current State with `plan_update`. If the trust hash covers anything the launcher cannot hold stable, stop and raise it with Robbie before Phase 6.

## Acceptance Criteria

- [ ] [MANUAL] The testdata README answers every question of plan 0032-z7t section 1.2
- [ ] [MANUAL] Plan 0030-nrn's open questions are ticked and its Current State carries the findings
- [ ] Root mcp.json added only with a plugin-root-anchored command form Codex is shown to expand (never cwd-relative), with a test that requires the anchored form
- [ ] Codex's hook discovery recorded for an installed plugin (root plugin.json, .claude-plugin manifests): whether it loads hooks/hooks.json by default and whether an explicit extensions.com.openai.hooks value with no hooks is accepted; .agents/plugins/marketplace.json returns only with a test proving Codex cannot load Claude Code's hooks

## Work Log
