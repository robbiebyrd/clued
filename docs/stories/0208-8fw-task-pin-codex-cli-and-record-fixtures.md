---
id: 0208-8fw
title: Pin Codex CLI and record fixtures
purpose: Real, redacted Codex rollouts and hook payloads that every Codex test and mapping is built from.
type: task
status: pending
priority: "3"
created: "2026-12-21T14:50:31.573Z"
updated: "2026-12-21T14:50:31.573Z"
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
    - ["0032-z7t", "included", ["1.1"]]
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

# Pin Codex CLI and record fixtures

## Problem Statement

The Codex rollout format, subagent transcripts and hook payloads are undocumented beyond the hook fields. The translator, daemon, restore and guards cannot be written or tested without real recorded data from a pinned Codex CLI.

## Steps

### 1: Install a pinned Codex CLI

Record the exact version in `mind-palace/session/agents/codex/testdata/README.md`.

### 2: Record scripted sessions

With `codex exec` in a scratch repository: plain prompt, shell calls, an `apply_patch` touching two files, a subagent, a compaction, a resume, a fork. Tee every hook payload to a file with a logging hook in `~/.codex/hooks.json`.

### 3: Redact and commit

Home paths to `/home/user`, usernames, hostnames, tokens, encrypted reasoning shortened. Plan 0032-z7t section 1.1.

## Acceptance Criteria

- [ ] [MANUAL] `testdata/rollouts/` and `testdata/hooks/` hold one recording per scenario of section 1.1 step 2, from the pinned version named in the README
- [ ] [MANUAL] No secret, other user's path or real hostname in the committed fixtures (grep for `$HOME`, `$USER`, `hostname`)

## Work Log
